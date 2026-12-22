package main

// 网络拓扑：真实数据聚合（K8s 节点 + blackbox 网络探测 + 静态拓扑模型）。
// 只读接口，不执行任何网络操作；探测数据来自 Prometheus（blackbox-exporter）。

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ---------- Prometheus 探测向量（自定义结构，保留 target 标签） ----------

type netProbeMetric struct {
	Metric map[string]string `json:"metric"`
	Value  []interface{}     `json:"value"`
}

type netProbeVector struct {
	Data struct {
		Result []netProbeMetric `json:"result"`
	} `json:"data"`
}

func netPromQuery(expr string) []netProbeMetric {
	params := url.Values{}
	params.Set("query", expr)
	var pv netProbeVector
	if err := doProm("/api/v1/query", params, &pv); err != nil {
		return nil
	}
	return pv.Data.Result
}

// netProbe 单条探测目标状态
type netProbe struct {
	IP      string  `json:"ip"`
	Label   string  `json:"label"`   // 拓扑中的角色名
	Type    string  `json:"type"`    // icmp / tcp22
	Group   string  `json:"group"`   // internet / wg / lan / vip
	Up      bool    `json:"up"`      // 最近 5 分钟是否有成功采样
	RttMs   float64 `json:"rttMs"`   // 最近一次时延
	HasData bool    `json:"hasData"` // Prometheus 是否有采样
	NodeName string `json:"nodeName"` // 命中的 K8s 节点名（如适用）
	Note    string  `json:"note"`    // 链路说明
}

type netNode struct {
	Name  string `json:"name"`
	Role  string `json:"role"` // master / worker / cloud
	IP    string `json:"ip"`
	Ready bool   `json:"ready"`
}

// 拓扑静态模型：网络元素角色标注（IP/角色是现场事实，状态是实时探测数据）
var netTopologyTargets = []struct {
	ip    string
	label string
	typ   string
	group string
	note  string
}{
	{"198.51.100.10", "云节点公网 ECS", "tcp22", "internet", "公网链路；安全组未放行 ICMP（2026-12-01 terraform 收紧后实测），改用 TCP 22 探测（白名单来源可达）"},
	{"10.8.0.2", "云节点 k8s-cloud01（WG 隧道）", "icmp", "wg", "WireGuard UDP 51820 隧道内网地址，master01 为 10.8.0.1"},
	{"192.0.2.2", "NAT 网关（VMware）", "icmp", "lan", "VMware NAT 虚拟网关，全集群出网出口"},
	{"192.0.2.1", "宿主机虚拟网卡", "icmp", "lan", "VMware 宿主机 Windows，vm-power-agent 18081"},
	{"192.0.2.200", "管理平台 VIP", "icmp", "vip", "keepalived 三主虚拟 IP，平台 18080 端口"},
	{"192.0.2.10", "master01（Harbor/构建机）", "icmp", "lan", "Harbor 18002 / NPS / 构建机 / WG 端点"},
	{"192.0.2.12", "master02", "icmp", "lan", "控制面副本"},
	{"192.0.2.13", "master03", "icmp", "lan", "控制面副本"},
	{"192.0.2.11", "node01（监控栈）", "icmp", "lan", "Prometheus/Grafana 所在节点"},
}

// stripNetPort 去掉 ip:port 里的端口（保留 IPv4 本体）
func stripNetPort(s string) string {
	if i := strings.LastIndex(s, ":"); i > 0 && strings.Contains(s, ".") {
		return s[:i]
	}
	return s
}

func netGroupOrder(g string) int {
	switch g {
	case "internet":
		return 0
	case "wg":
		return 1
	case "vip":
		return 2
	default:
		return 3
	}
}

// GET /api/network/topology
func netTopology(c *gin.Context) {
	now := time.Now()

	// 1) 探测数据：5 分钟窗口内是否有成功采样 + 最近时延
	success := map[string]bool{}
	rtt := map[string]float64{}
	for _, r := range netPromQuery(`max_over_time(probe_success{job=~".*blackbox.*|.*network-probe.*"}[5m])`) {
		ip := stripNetPort(r.Metric["target"])
		if ip == "" || len(r.Value) < 2 {
			continue
		}
		if v, err := strconv.ParseFloat(fmt.Sprint(r.Value[1]), 64); err == nil && v == 1 {
			success[ip] = true
		}
	}
	for _, r := range netPromQuery(`probe_duration_seconds{job=~".*blackbox.*|.*network-probe.*"}`) {
		ip := stripNetPort(r.Metric["target"])
		if ip == "" || len(r.Value) < 2 {
			continue
		}
		if v, err := strconv.ParseFloat(fmt.Sprint(r.Value[1]), 64); err == nil {
			rtt[ip] = v * 1000
		}
	}

	// 2) K8s 节点真实状态
	nodes := []netNode{}
	ip2node := map[string]string{}
	if cl, err := getClients(); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if list, err := cl.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{}); err == nil {
			for _, n := range list.Items {
				role := "worker"
				if _, ok := n.Labels["node-role.kubernetes.io/control-plane"]; ok {
					role = "master"
				} else if _, ok := n.Labels["node-role.kubernetes.io/master"]; ok {
					role = "master"
				}
				nd := netNode{Name: n.Name, Role: role, Ready: netNodeReady(n)}
				for _, a := range n.Status.Addresses {
					if a.Type == corev1.NodeInternalIP {
						nd.IP = a.Address
					}
				}
				nodes = append(nodes, nd)
				if nd.IP != "" {
					ip2node[nd.IP] = nd.Name
				}
			}
		}
	}

	// 3) 组装探测目标（静态模型 + 实时状态 + 节点名标注）
	probes := []netProbe{}
	for _, t := range netTopologyTargets {
		p := netProbe{
			IP: t.ip, Label: t.label, Type: t.typ, Group: t.group, Note: t.note,
			Up: success[t.ip], HasData: success[t.ip] || rtt[t.ip] > 0, RttMs: rtt[t.ip],
			NodeName: ip2node[t.ip],
		}
		probes = append(probes, p)
	}
	sort.Slice(probes, func(i, j int) bool {
		oi, oj := netGroupOrder(probes[i].Group), netGroupOrder(probes[j].Group)
		if oi != oj {
			return oi < oj
		}
		return probes[i].IP < probes[j].IP
	})

	// 4) 汇总
	upCount, rttSum, rttN := 0, 0.0, 0
	wgRtt := -1.0
	for _, p := range probes {
		if p.Up {
			upCount++
			if p.Group == "lan" || p.Group == "vip" {
				rttSum += p.RttMs
				rttN++
			}
			if p.Group == "wg" {
				wgRtt = p.RttMs
			}
		}
	}
	avgLan := 0.0
	if rttN > 0 {
		avgLan = rttSum / float64(rttN)
	}

	c.JSON(http.StatusOK, gin.H{
		"collectedAt": now.Format("2006-01-02 15:04:05"),
		"probes":      probes,
		"nodes":       nodes,
		"summary": gin.H{
			"totalTargets": len(probes),
			"upTargets":    upCount,
			"avgLanRttMs":  avgLan,
			"wgRttMs":      wgRtt,
			"allUp":        upCount == len(probes),
		},
		"meta": gin.H{
			"prober":     "blackbox-exporter v0.25.0（monitoring/blackbox-exporter:v0.25.0）",
			"prometheus": prometheusURL,
			"topologyModel": []string{
				"公网链路：云节点 ECS 198.51.100.10（TCP22 探测，安全组未放行 ICMP）",
				"WireGuard 隧道：master01 10.8.0.1 ↔ k8s-cloud01 10.8.0.2（UDP 51820）",
				"局域网：VMware NAT 网关 192.0.2.2 扇出到 5 台节点；宿主机 .1 独立接入",
				"VIP：keepalived 192.0.2.200（master01/02/03 竞选），平台 18080",
				"k8s-node02 处于主动关机状态（用户确认），不参与探测",
			},
		},
	})
}

func netNodeReady(n corev1.Node) bool {
	for _, c := range n.Status.Conditions {
		if c.Type == corev1.NodeReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}
