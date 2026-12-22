package main

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// =============================================================================
// 一键巡检报告模块
//   1. /api/report/data   —— 返回结构化巡检数据（供前端预览）
//   2. /api/report/export?format=md|html —— 生成文件下载（Markdown / HTML）
// 数据来源：K8s API（节点/Pod/工作负载/事件）+ Prometheus（告警/证书）
// 注意：报告为"实时快照"，不落库；每次点击现场采集。
// =============================================================================

// ---- 数据结构 ----

type inspectNode struct {
	Name       string  `json:"name"`
	Status     string  `json:"status"`
	Roles      string  `json:"roles"`
	InternalIP string  `json:"internalIP"`
	OS         string  `json:"os"`
	Kernel     string  `json:"kernel"`
	Kubelet    string  `json:"kubelet"`
	CPUCap     string  `json:"cpuCap"`
	MemCap     string  `json:"memCap"`
	CPUUsePct  float64 `json:"cpuUsePct"`
	MemUsePct  float64 `json:"memUsePct"`
	HasMetrics bool    `json:"hasMetrics"`
}

type inspectWorkload struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Replicas  int32  `json:"replicas"`
	Ready     int32  `json:"ready"`
}

type inspectPod struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	Node      string `json:"node"`
	Restarts  int32  `json:"restarts"`
}

type inspectEvent struct {
	Namespace string `json:"namespace"`
	Object    string `json:"object"`
	Reason    string `json:"reason"`
	Message   string `json:"message"`
	Age       string `json:"age"`
}

type inspectAlert struct {
	Name     string `json:"name"`
	Severity string `json:"severity"`
	Instance string `json:"instance"`
	Summary  string `json:"summary"`
	Silenced bool   `json:"silenced"`
}

type inspectReport struct {
	GeneratedAt    string            `json:"generatedAt"`
	Version        string            `json:"version"`
	ClusterIP      string            `json:"clusterIP"`
	NodeTotal      int               `json:"nodeTotal"`
	NodeReady      int               `json:"nodeReady"`
	Nodes          []inspectNode     `json:"nodes"`
	PodTotal       int               `json:"podTotal"`
	PodRunning     int               `json:"podRunning"`
	PodAbnormal    []inspectPod      `json:"podAbnormal"`
	NamespaceTotal int               `json:"namespaceTotal"`
	Workloads      []inspectWorkload `json:"workloads"`
	Warnings       []inspectEvent    `json:"warnings"`
	Alerts         []inspectAlert    `json:"alerts"`
	AlertTotal     int               `json:"alertTotal"`
	AlertReal      int               `json:"alertReal"` // 未静默（真实待处理）
	CertMinDays    float64           `json:"certMinDays"`
	CertAvailable  bool              `json:"certAvailable"`
	TargetsUp      int               `json:"targetsUp"`
	TargetsDown    int               `json:"targetsDown"`
}

// ---- 采集逻辑 ----

// collectReport 现场采集集群快照。各子项失败不中断整体，降级为空。
func collectReport(ctx context.Context) (*inspectReport, error) {
	cl, err := getClients()
	if err != nil {
		return nil, err
	}
	r := &inspectReport{
		GeneratedAt: time.Now().Format("2006-01-02 15:04:05"),
		Nodes:       []inspectNode{},
		PodAbnormal: []inspectPod{},
		Workloads:   []inspectWorkload{},
		Warnings:    []inspectEvent{},
		Alerts:      []inspectAlert{},
	}

	// 集群版本
	if v, e := cl.Discovery.ServerVersion(); e == nil {
		r.Version = v.GitVersion
	}
	if cl.Config != nil {
		r.ClusterIP = strings.TrimPrefix(cl.Config.Host, "https://")
	}

	// --- 节点 ---
	nodeList, err := cl.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	r.NodeTotal = len(nodeList.Items)
	// 节点指标（metrics-server 可选）
	nodeMetrics := map[string]struct{ cpu, mem int64 }{}
	if cl.HasMetrics && cl.Metrics != nil {
		if ml, e := cl.Metrics.MetricsV1beta1().NodeMetricses().List(ctx, metav1.ListOptions{}); e == nil {
			for _, m := range ml.Items {
				nodeMetrics[m.Name] = struct{ cpu, mem int64 }{
					m.Usage.Cpu().MilliValue(), m.Usage.Memory().Value(),
				}
			}
		}
	}
	for _, n := range nodeList.Items {
		status := "Unknown"
		var ip, osImg, kernel, kubelet string
		for _, c := range n.Status.Conditions {
			if c.Type == corev1.NodeReady {
				if c.Status == corev1.ConditionTrue {
					status = "Ready"
					r.NodeReady++
				} else {
					status = "NotReady"
				}
			}
		}
		for _, a := range n.Status.Addresses {
			if a.Type == corev1.NodeInternalIP {
				ip = a.Address
			}
		}
		osImg = n.Status.NodeInfo.OSImage
		kernel = n.Status.NodeInfo.KernelVersion
		kubelet = n.Status.NodeInfo.KubeletVersion
		roles := "-"
		for k := range n.Labels {
			if strings.HasPrefix(k, "node-role.kubernetes.io/") {
				roles = strings.TrimPrefix(k, "node-role.kubernetes.io/")
			}
		}
		nm := inspectNode{
			Name: n.Name, Status: status, Roles: roles, InternalIP: ip,
			OS: osImg, Kernel: kernel, Kubelet: kubelet,
			CPUCap:     fmt.Sprintf("%.0f", float64(n.Status.Capacity.Cpu().MilliValue())/1000),
			MemCap:     humanBytes(n.Status.Capacity.Memory().Value()),
			HasMetrics: false,
		}
		if mu, ok := nodeMetrics[n.Name]; ok {
			nm.HasMetrics = true
			nm.CPUUsePct = pct(mu.cpu, n.Status.Capacity.Cpu().MilliValue())
			nm.MemUsePct = pct(mu.mem, n.Status.Capacity.Memory().Value())
		}
		r.Nodes = append(r.Nodes, nm)
	}
	sort.Slice(r.Nodes, func(i, j int) bool { return r.Nodes[i].Name < r.Nodes[j].Name })

	// --- Pod / 命名空间 ---
	podList, err := cl.Clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	r.PodTotal = len(podList.Items)
	for _, p := range podList.Items {
		if p.Status.Phase == corev1.PodRunning {
			r.PodRunning++
			continue
		}
		// 已完成的 Job Pod 不算异常
		if p.Status.Phase == corev1.PodSucceeded {
			continue
		}
		restarts := int32(0)
		for _, cs := range p.Status.ContainerStatuses {
			restarts += cs.RestartCount
		}
		r.PodAbnormal = append(r.PodAbnormal, inspectPod{
			Namespace: p.Namespace, Name: p.Name,
			Status: string(p.Status.Phase), Node: p.Spec.NodeName, Restarts: restarts,
		})
	}
	sort.Slice(r.PodAbnormal, func(i, j int) bool { return r.PodAbnormal[i].Name < r.PodAbnormal[j].Name })
	if ns, e := cl.Clientset.CoreV1().Namespaces().List(ctx, metav1.ListOptions{}); e == nil {
		r.NamespaceTotal = len(ns.Items)
	}

	// --- 工作负载（Deployment/StatefulSet/DaemonSet）---
	if dl, e := cl.Clientset.AppsV1().Deployments("").List(ctx, metav1.ListOptions{}); e == nil {
		for _, d := range dl.Items {
			replicas := int32(1)
			if d.Spec.Replicas != nil {
				replicas = *d.Spec.Replicas
			}
			r.Workloads = append(r.Workloads, inspectWorkload{"Deployment", d.Namespace, d.Name, replicas, d.Status.ReadyReplicas})
		}
	}
	if sl, e := cl.Clientset.AppsV1().StatefulSets("").List(ctx, metav1.ListOptions{}); e == nil {
		for _, s := range sl.Items {
			replicas := int32(1)
			if s.Spec.Replicas != nil {
				replicas = *s.Spec.Replicas
			}
			r.Workloads = append(r.Workloads, inspectWorkload{"StatefulSet", s.Namespace, s.Name, replicas, s.Status.ReadyReplicas})
		}
	}
	if dsl, e := cl.Clientset.AppsV1().DaemonSets("").List(ctx, metav1.ListOptions{}); e == nil {
		for _, d := range dsl.Items {
			r.Workloads = append(r.Workloads, inspectWorkload{"DaemonSet", d.Namespace, d.Name, d.Status.DesiredNumberScheduled, d.Status.NumberReady})
		}
	}
	sort.Slice(r.Workloads, func(i, j int) bool {
		if r.Workloads[i].Kind != r.Workloads[j].Kind {
			return r.Workloads[i].Kind < r.Workloads[j].Kind
		}
		return r.Workloads[i].Name < r.Workloads[j].Name
	})

	// --- 近 1 小时 Warning 事件 ---
	if evs, e := cl.Clientset.CoreV1().Events("").List(ctx, metav1.ListOptions{}); e == nil {
		for _, ev := range evs.Items {
			if ev.Type != corev1.EventTypeWarning {
				continue
			}
			// 用事件时间戳过滤最近 1 小时（无时间戳则纳入）
			if ev.LastTimestamp.Time.After(time.Now().Add(-time.Hour)) ||
				(ev.LastTimestamp.IsZero() && ev.EventTime.Time.After(time.Now().Add(-time.Hour))) {
				r.Warnings = append(r.Warnings, inspectEvent{
					Namespace: ev.Namespace,
					Object:    ev.InvolvedObject.Kind + "/" + ev.InvolvedObject.Name,
					Reason:    ev.Reason,
					Message:   ev.Message,
					Age:       fmt.Sprintf("%d次", ev.Count),
				})
			}
		}
	}
	// 消息太长截断，避免报告臃肿
	for i := range r.Warnings {
		if len(r.Warnings[i].Message) > 200 {
			r.Warnings[i].Message = r.Warnings[i].Message[:200] + "…"
		}
	}
	sort.Slice(r.Warnings, func(i, j int) bool { return r.Warnings[i].Reason < r.Warnings[j].Reason })

	// --- Prometheus 数据：告警 / 证书 / 采集目标 ---
	// /api/v1/alerts 的结构与 /api/v1/query 不同：告警在 data.alerts[]，
	// 每条含 labels / annotations / state，需要专用结构解析。
	type alertResp struct {
		Data struct {
			Alerts []struct {
				Labels      map[string]string `json:"labels"`
				Annotations map[string]string `json:"annotations"`
				State       string            `json:"state"`
			} `json:"alerts"`
		} `json:"data"`
	}
	silenced := alertmanagerSilencedSet()
	var av alertResp
	if e := doProm("/api/v1/alerts", nil, &av); e == nil {
		for _, item := range av.Data.Alerts {
			if item.State != "firing" {
				continue
			}
			name := item.Labels["alertname"]
			inst := item.Labels["instance"]
			if inst == "" {
				inst = item.Labels["namespace"]
			}
			if inst == "" {
				inst = item.Labels["job"]
			}
			a := inspectAlert{
				Name:     name,
				Severity: item.Labels["severity"],
				Instance: inst,
				Summary:  item.Annotations["description"],
			}
			if a.Summary == "" {
				a.Summary = item.Annotations["summary"]
			}
			if len(a.Summary) > 160 {
				a.Summary = a.Summary[:160] + "…"
			}
			// 复用管理平台统一的静默键规则，保证与监控中心口径一致
			a.Silenced = silenced[amAlertKey(item.Labels)]
			r.Alerts = append(r.Alerts, a)
		}
	}
	r.AlertTotal = len(r.Alerts)
	for _, a := range r.Alerts {
		if !a.Silenced {
			r.AlertReal++
		}
	}
	sort.Slice(r.Alerts, func(i, j int) bool {
		if r.Alerts[i].Silenced != r.Alerts[j].Silenced {
			return !r.Alerts[i].Silenced
		}
		return r.Alerts[i].Name < r.Alerts[j].Name
	})

	// 证书最小剩余天数（apiserver 直方图 P1 分位）
	q := url.Values{}
	q.Set("query", `histogram_quantile(0.01, sum by (le) (rate(apiserver_client_certificate_expiration_seconds_bucket[5m])))`)
	var cv promVector
	if e := doProm("/api/v1/query", q, &cv); e == nil && len(cv.Data.Result) > 0 {
		var f float64
		if _, e := fmt.Sscanf(cv.Data.Result[0].Value[1].(string), "%f", &f); e == nil {
			r.CertMinDays = f / 86400
			r.CertAvailable = true
		}
	}

	// 采集目标 up/down
	q2 := url.Values{}
	q2.Set("query", "up")
	var tv promVector
	if e := doProm("/api/v1/query", q2, &tv); e == nil {
		for _, item := range tv.Data.Result {
			var f float64
			if _, e := fmt.Sscanf(item.Value[1].(string), "%f", &f); e == nil {
				if f == 0 {
					r.TargetsDown++
				} else {
					r.TargetsUp++
				}
			}
		}
	}
	return r, nil
}

// ---- Handler ----

func reportData(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	r, err := collectReport(ctx)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, r)
}

func reportExport(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	r, err := collectReport(ctx)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	format := c.Query("format")
	date := time.Now().Format("20060102-1504")
	if format == "md" {
		c.Header("Content-Type", "text/markdown; charset=utf-8")
		c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="k8s-inspect-%s.md"`, date))
		c.String(http.StatusOK, renderReportMarkdown(r))
		return
	}
	// 默认 HTML
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="k8s-inspect-%s.html"`, date))
	c.String(http.StatusOK, renderReportHTML(r))
}

// ---- Markdown 渲染 ----

func renderReportMarkdown(r *inspectReport) string {
	var b strings.Builder
	b.WriteString("# Kubernetes 集群巡检报告\n\n")
	fmt.Fprintf(&b, "> 生成时间：%s　|　集群版本：%s　|　采集地址：%s\n\n", r.GeneratedAt, r.Version, r.ClusterIP)

	b.WriteString("## 一、总体概况\n\n")
	fmt.Fprintf(&b, "- **节点**：%d 个，其中 %d 个 Ready\n", r.NodeTotal, r.NodeReady)
	fmt.Fprintf(&b, "- **Pod**：%d 个，运行中 %d 个，异常 %d 个\n", r.PodTotal, r.PodRunning, len(r.PodAbnormal))
	fmt.Fprintf(&b, "- **命名空间**：%d 个　|　**工作负载**：%d 个\n", r.NamespaceTotal, len(r.Workloads))
	fmt.Fprintf(&b, "- **活动告警**：%d 条（未静默 %d 条）\n", r.AlertTotal, r.AlertReal)
	fmt.Fprintf(&b, "- **采集目标**：%d up / %d down\n", r.TargetsUp, r.TargetsDown)
	if r.CertAvailable {
		fmt.Fprintf(&b, "- **证书最短剩余**：%.0f 天\n", r.CertMinDays)
	}
	b.WriteString("\n")

	b.WriteString("## 二、节点状态\n\n")
	b.WriteString("| 节点 | 状态 | 角色 | IP | OS | Kubelet | CPU 容量 | 内存容量 | CPU 使用 | 内存使用 |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|---|\n")
	for _, n := range r.Nodes {
		cpuUse, memUse := "-", "-"
		if n.HasMetrics {
			cpuUse = fmt.Sprintf("%.1f%%", n.CPUUsePct)
			memUse = fmt.Sprintf("%.1f%%", n.MemUsePct)
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s 核 | %s | %s | %s |\n",
			n.Name, n.Status, n.Roles, n.InternalIP, n.OS, n.Kubelet, n.CPUCap, n.MemCap, cpuUse, memUse)
	}
	b.WriteString("\n")

	b.WriteString("## 三、异常 Pod\n\n")
	if len(r.PodAbnormal) == 0 {
		b.WriteString("无异常 Pod。\n\n")
	} else {
		b.WriteString("| 命名空间 | Pod | 状态 | 所在节点 | 重启次数 |\n|---|---|---|---|---|\n")
		for _, p := range r.PodAbnormal {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %d |\n", p.Namespace, p.Name, p.Status, p.Node, p.Restarts)
		}
		b.WriteString("\n")
	}

	b.WriteString("## 四、工作负载\n\n")
	b.WriteString("| 类型 | 命名空间 | 名称 | 期望副本 | 就绪副本 |\n|---|---|---|---|---|\n")
	for _, w := range r.Workloads {
		fmt.Fprintf(&b, "| %s | %s | %s | %d | %d |\n", w.Kind, w.Namespace, w.Name, w.Replicas, w.Ready)
	}
	b.WriteString("\n")

	b.WriteString("## 五、活动告警\n\n")
	if len(r.Alerts) == 0 {
		b.WriteString("无活动告警。\n\n")
	} else {
		b.WriteString("| 告警 | 级别 | 对象 | 状态 | 说明 |\n|---|---|---|---|---|\n")
		for _, a := range r.Alerts {
			st := "待处理"
			if a.Silenced {
				st = "已静默"
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", a.Name, a.Severity, a.Instance, st, a.Summary)
		}
		b.WriteString("\n")
	}

	b.WriteString("## 六、近 1 小时 Warning 事件\n\n")
	if len(r.Warnings) == 0 {
		b.WriteString("无 Warning 事件。\n\n")
	} else {
		b.WriteString("| 命名空间 | 对象 | 原因 | 次数 | 消息 |\n|---|---|---|---|---|\n")
		for _, e := range r.Warnings {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", e.Namespace, e.Object, e.Reason, e.Age, e.Message)
		}
		b.WriteString("\n")
	}
	b.WriteString("---\n\n*本报告由 K8s 管理平台一键生成，为实时快照，仅供参考。*\n")
	return b.String()
}

// ---- HTML 渲染 ----

func renderReportHTML(r *inspectReport) string {
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><html lang="zh-CN"><head><meta charset="UTF-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>K8s 集群巡检报告</title>
<style>
*{margin:0;padding:0;box-sizing:border-box}
body{font-family:"Microsoft YaHei","PingFang SC",sans-serif;background:#f5f7fa;color:#2c3e50;padding:32px 20px}
.wrap{max-width:1100px;margin:0 auto;background:#fff;border-radius:12px;padding:40px;box-shadow:0 2px 12px rgba(0,0,0,.06)}
h1{font-size:28px;color:#1a1a2e;border-bottom:3px solid #326ce5;padding-bottom:14px;margin-bottom:12px}
.meta{color:#7f8c8d;font-size:13px;margin-bottom:28px}
h2{font-size:19px;color:#326ce5;margin:30px 0 14px;padding-left:10px;border-left:4px solid #326ce5}
.cards{display:grid;grid-template-columns:repeat(auto-fit,minmax(160px,1fr));gap:14px;margin-bottom:20px}
.card{background:#f8fafc;border:1px solid #e8edf3;border-radius:10px;padding:18px;text-align:center}
.card .v{font-size:28px;font-weight:700;color:#326ce5}
.card .l{font-size:12px;color:#7f8c8d;margin-top:6px}
.card.warn .v{color:#e6a23c}.card.bad .v{color:#f56c6c}.card.ok .v{color:#67c23a}
table{width:100%;border-collapse:collapse;font-size:13px;margin-bottom:10px}
th{background:#eef3fb;color:#34495e;text-align:left;padding:10px 12px;border:1px solid #dfe6f0}
td{padding:9px 12px;border:1px solid #e8edf3}
tr:nth-child(even) td{background:#fafbfd}
.tag{display:inline-block;padding:2px 9px;border-radius:10px;font-size:12px}
.tag.ok{background:#e8f8ee;color:#67c23a}.tag.bad{background:#fdecec;color:#f56c6c}.tag.warn{background:#fdf6ec;color:#e6a23c}
.foot{margin-top:34px;padding-top:16px;border-top:1px solid #e8edf3;color:#9aa4bd;font-size:12px;text-align:center}
@media print{body{background:#fff;padding:0}.wrap{box-shadow:none}}
</style></head><body><div class="wrap">`)
	fmt.Fprintf(&b, `<h1>Kubernetes 集群巡检报告</h1>
<div class="meta">生成时间：%s　|　集群版本：%s　|　采集地址：%s</div>`, r.GeneratedAt, r.Version, html.EscapeString(r.ClusterIP))

	// 概况卡片
	nodeCls := "ok"
	if r.NodeReady < r.NodeTotal {
		nodeCls = "warn"
	}
	alertCls := "ok"
	if r.AlertReal > 0 {
		alertCls = "warn"
	}
	podCls := "ok"
	if len(r.PodAbnormal) > 0 {
		podCls = "warn"
	}
	fmt.Fprintf(&b, `<h2>一、总体概况</h2><div class="cards">
<div class="card %s"><div class="v">%d/%d</div><div class="l">Ready 节点</div></div>
<div class="card %s"><div class="v">%d</div><div class="l">异常 Pod</div></div>
<div class="card %s"><div class="v">%d</div><div class="l">待处理告警</div></div>
<div class="card"><div class="v">%d</div><div class="l">工作负载</div></div>
<div class="card"><div class="v">%d/%d</div><div class="l">采集目标 Up/Down</div></div>
</div>`, nodeCls, r.NodeReady, r.NodeTotal, podCls, len(r.PodAbnormal), alertCls, r.AlertReal, len(r.Workloads), r.TargetsUp, r.TargetsDown)
	if r.CertAvailable {
		certCls := "ok"
		if r.CertMinDays < 30 {
			certCls = "warn"
		}
		fmt.Fprintf(&b, `<p style="font-size:13px;color:#606266;margin-bottom:8px">证书最短剩余有效期：<span class="tag %s">%.0f 天</span></p>`, certCls, r.CertMinDays)
	}

	// 节点
	b.WriteString(`<h2>二、节点状态</h2><table><tr><th>节点</th><th>状态</th><th>角色</th><th>IP</th><th>OS</th><th>Kubelet</th><th>CPU 容量</th><th>内存容量</th><th>CPU 使用</th><th>内存使用</th></tr>`)
	for _, n := range r.Nodes {
		stCls := "ok"
		if n.Status != "Ready" {
			stCls = "bad"
		}
		cpuUse, memUse := "-", "-"
		if n.HasMetrics {
			cpuUse = fmt.Sprintf("%.1f%%", n.CPUUsePct)
			memUse = fmt.Sprintf("%.1f%%", n.MemUsePct)
		}
		fmt.Fprintf(&b, `<tr><td>%s</td><td><span class="tag %s">%s</span></td><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s 核</td><td>%s</td><td>%s</td><td>%s</td></tr>`,
			html.EscapeString(n.Name), stCls, n.Status, html.EscapeString(n.Roles), n.InternalIP,
			html.EscapeString(n.OS), n.Kubelet, n.CPUCap, n.MemCap, cpuUse, memUse)
	}
	b.WriteString(`</table>`)

	// 异常 Pod
	b.WriteString(`<h2>三、异常 Pod</h2>`)
	if len(r.PodAbnormal) == 0 {
		b.WriteString(`<p style="color:#67c23a">无异常 Pod。</p>`)
	} else {
		b.WriteString(`<table><tr><th>命名空间</th><th>Pod</th><th>状态</th><th>所在节点</th><th>重启次数</th></tr>`)
		for _, p := range r.PodAbnormal {
			fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td><span class="tag warn">%s</span></td><td>%s</td><td>%d</td></tr>`,
				html.EscapeString(p.Namespace), html.EscapeString(p.Name), p.Status, html.EscapeString(p.Node), p.Restarts)
		}
		b.WriteString(`</table>`)
	}

	// 工作负载
	b.WriteString(`<h2>四、工作负载</h2><table><tr><th>类型</th><th>命名空间</th><th>名称</th><th>期望副本</th><th>就绪副本</th></tr>`)
	for _, w := range r.Workloads {
		cls := "ok"
		if w.Ready < w.Replicas {
			cls = "warn"
		}
		fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td>%s</td><td>%d</td><td><span class="tag %s">%d</span></td></tr>`,
			w.Kind, html.EscapeString(w.Namespace), html.EscapeString(w.Name), w.Replicas, cls, w.Ready)
	}
	b.WriteString(`</table>`)

	// 告警
	b.WriteString(`<h2>五、活动告警</h2>`)
	if len(r.Alerts) == 0 {
		b.WriteString(`<p style="color:#67c23a">无活动告警。</p>`)
	} else {
		b.WriteString(`<table><tr><th>告警</th><th>级别</th><th>对象</th><th>状态</th><th>说明</th></tr>`)
		for _, a := range r.Alerts {
			stCls, st := "warn", "待处理"
			if a.Silenced {
				stCls, st = "ok", "已静默"
			}
			fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td>%s</td><td><span class="tag %s">%s</span></td><td>%s</td></tr>`,
				html.EscapeString(a.Name), html.EscapeString(a.Severity), html.EscapeString(a.Instance),
				stCls, st, html.EscapeString(a.Summary))
		}
		b.WriteString(`</table>`)
	}

	// 事件
	b.WriteString(`<h2>六、近 1 小时 Warning 事件</h2>`)
	if len(r.Warnings) == 0 {
		b.WriteString(`<p style="color:#67c23a">无 Warning 事件。</p>`)
	} else {
		b.WriteString(`<table><tr><th>命名空间</th><th>对象</th><th>原因</th><th>次数</th><th>消息</th></tr>`)
		for _, e := range r.Warnings {
			fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>`,
				html.EscapeString(e.Namespace), html.EscapeString(e.Object), html.EscapeString(e.Reason),
				html.EscapeString(e.Age), html.EscapeString(e.Message))
		}
		b.WriteString(`</table>`)
	}
	b.WriteString(`<div class="foot">本报告由 K8s 管理平台一键生成，为实时快照，仅供参考。</div></div></body></html>`)
	return b.String()
}
