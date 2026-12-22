package main

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// overview 集群概览：节点/Pod/命名空间数量、CPU/内存请求与容量、版本
func overview(c *gin.Context) {
	cl, err := getClients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	nodes, err := cl.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	pods, err := cl.Clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	nss, _ := cl.Clientset.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})

	var cpuCap, memCap, cpuReq, memReq int64
	readyNodes := 0
	for _, n := range nodes.Items {
		for _, cond := range n.Status.Conditions {
			if cond.Type == corev1.NodeReady && cond.Status == corev1.ConditionTrue {
				readyNodes++
			}
		}
		cpuCap += n.Status.Capacity.Cpu().MilliValue()
		memCap += n.Status.Capacity.Memory().Value()
	}
	runningPods := 0
	for _, p := range pods.Items {
		if p.Status.Phase == corev1.PodRunning {
			runningPods++
		}
		for _, ct := range p.Spec.Containers {
			if r := ct.Resources.Requests.Cpu(); r != nil {
				cpuReq += r.MilliValue()
			}
			if r := ct.Resources.Requests.Memory(); r != nil {
				memReq += r.Value()
			}
		}
	}
	ver := "unknown"
	if v, e := cl.Discovery.ServerVersion(); e == nil {
		ver = v.GitVersion
	}

	// 如果 metrics-server 可用，用真实使用量覆盖 request 估算
	cpuUsed, memUsed := cpuReq, memReq
	metricsMode := "request"
	if cl.HasMetrics && cl.Metrics != nil {
		if mlist, e := cl.Metrics.MetricsV1beta1().NodeMetricses().List(ctx, metav1.ListOptions{}); e == nil {
			var cu, mu int64
			for _, m := range mlist.Items {
				cu += m.Usage.Cpu().MilliValue()
				mu += m.Usage.Memory().Value()
			}
			if cu > 0 || mu > 0 {
				cpuUsed, memUsed = cu, mu
				metricsMode = "metrics-server"
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"version":        ver,
		"hasMetrics":     cl.HasMetrics,
		"metricsMode":    metricsMode,
		"nodes":          len(nodes.Items),
		"readyNodes":     readyNodes,
		"pods":           len(pods.Items),
		"runningPods":    runningPods,
		"namespaces":     len(nss.Items),
		"cpuCapacity":    cpuCap,
		"cpuUsed":        cpuUsed,
		"cpuUsedPercent": pct(cpuUsed, cpuCap),
		"memCapacity":    memCap,
		"memUsed":        memUsed,
		"memUsedPercent": pct(memUsed, memCap),
		"cpuCapacityStr": fmt.Sprintf("%.0f cores", float64(cpuCap)/1000),
		"cpuUsedStr":     fmt.Sprintf("%.2f cores", float64(cpuUsed)/1000),
		"memCapacityStr": humanBytes(memCap),
		"memUsedStr":     humanBytes(memUsed),
	})
}

// nodeDiskStat 单个节点的根分区磁盘容量/可用量（单位：字节）
type nodeDiskStat struct {
	Size  int64
	Avail int64
}

// diskCache 磁盘用量缓存：Prometheus 查询有一定成本，30 秒 TTL 内复用结果，
// 避免前端自动刷新（30s 间隔）时每次都打两次 Prometheus。
var (
	diskCacheMu   sync.Mutex
	diskCacheAt   time.Time
	diskCacheData map[string]nodeDiskStat
)

// nodeDiskUsage 从 Prometheus 的 node-exporter 读取各节点根分区磁盘用量。
// 说明：K8s 的 Node 对象本身不暴露磁盘使用率，node-exporter 的
// node_filesystem_size_bytes / node_filesystem_avail_bytes 才是可靠来源。
// 返回 map 的 key 是节点内部 IP（与 /nodes 的 internalIP 对应）。
func nodeDiskUsage() map[string]nodeDiskStat {
	// 命中 30 秒缓存直接返回
	diskCacheMu.Lock()
	if diskCacheAt.Add(30 * time.Second).After(time.Now()) && diskCacheData != nil {
		data := diskCacheData
		diskCacheMu.Unlock()
		return data
	}
	diskCacheMu.Unlock()

	result := make(map[string]nodeDiskStat)
	// 只看根分区 "/"，排除 tmpfs/overlay/squashfs 等虚拟文件系统，
	// 避免把容器镜像层或内存盘算进磁盘使用率。
	const selector = `{job="node-exporter",mountpoint="/",fstype!~"tmpfs|overlay|squashfs"}`

	// queryMetric 查询单个指标，按实例 IP 汇总；Prometheus 不可用时返回空 map，
	// 页面会显示 "-"，不影响 CPU/内存等其它字段。
	queryMetric := func(metric string) map[string]int64 {
		values := make(map[string]int64)
		var pv promVector
		params := url.Values{}
		params.Set("query", metric+selector)
		if err := doProm("/api/v1/query", params, &pv); err != nil {
			return values
		}
		for _, r := range pv.Data.Result {
			// instance 形如 "192.0.2.10:9100"，取冒号前的 IP
			ip := strings.Split(r.Metric["instance"], ":")[0]
			if ip == "" || len(r.Value) < 2 {
				continue
			}
			v, err := strconv.ParseFloat(fmt.Sprint(r.Value[1]), 64)
			if err != nil {
				continue
			}
			values[ip] = int64(v)
		}
		return values
	}

	sizes := queryMetric("node_filesystem_size_bytes")
	avails := queryMetric("node_filesystem_avail_bytes")
	for ip, size := range sizes {
		if size <= 0 {
			continue
		}
		result[ip] = nodeDiskStat{Size: size, Avail: avails[ip]}
	}

	// 回填缓存（即使结果为空也缓存，避免 Prometheus 故障时每 30s 都白等超时）
	diskCacheMu.Lock()
	diskCacheAt = time.Now()
	diskCacheData = result
	diskCacheMu.Unlock()
	return result
}

// nodes 节点列表（带指标、状态、版本、IP）
func nodes(c *gin.Context) {
	cl, err := getClients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	list, err := cl.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	// metrics map
	usage := map[string]corev1.ResourceList{}
	if cl.HasMetrics && cl.Metrics != nil {
		if ml, e := cl.Metrics.MetricsV1beta1().NodeMetricses().List(ctx, metav1.ListOptions{}); e == nil {
			for _, m := range ml.Items {
				usage[m.Name] = m.Usage
			}
		}
	}
	// 磁盘使用率来自 node-exporter；与 internalIP 对应
	diskUsage := nodeDiskUsage()
	// Pod 数量统计：一次拉全量后按 nodeName 本地分组，
	// 替代原先"每个节点发一次全量 Pod List"的 N+1 模式（N 节点 = N 次串行全量请求）。
	podCountByNode := map[string]int{}
	if pl, e := cl.Clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{}); e == nil {
		for _, p := range pl.Items {
			podCountByNode[p.Spec.NodeName]++
		}
	}
	type nodeView struct {
		Name, Status, Roles, Version, OS, Kernel, ContainerRuntime string
		InternalIP, CPUCap, CPUUsed, MemCap, MemUsed               string
		CPUPercent, MemPercent                                     float64
		Pods                                                       int
		Age                                                        string
	}
	out := make([]map[string]interface{}, 0, len(list.Items))
	for _, n := range list.Items {
		status := "NotReady"
		for _, cond := range n.Status.Conditions {
			if cond.Type == corev1.NodeReady && cond.Status == corev1.ConditionTrue {
				status = "Ready"
			}
		}
		roles := "worker"
		if _, ok := n.Labels["node-role.kubernetes.io/control-plane"]; ok {
			roles = "control-plane"
		} else if _, ok := n.Labels["node-role.kubernetes.io/master"]; ok {
			roles = "master"
		}
		internalIP := ""
		for _, a := range n.Status.Addresses {
			if a.Type == corev1.NodeInternalIP {
				internalIP = a.Address
			}
		}
		cpuCap := n.Status.Capacity.Cpu().MilliValue()
		memCap := n.Status.Capacity.Memory().Value()
		var cpuUsed, memUsed int64
		if u, ok := usage[n.Name]; ok {
			if r := u.Cpu(); r != nil {
				cpuUsed = r.MilliValue()
			}
			if r := u.Memory(); r != nil {
				memUsed = r.Value()
			}
		}
		podCount := podCountByNode[n.Name]
		// 磁盘：默认 "-" 表示 node-exporter 无数据（节点离线或未部署 exporter）
		diskCapStr, diskUsedStr, diskFreeStr, diskPercent := "-", "-", "-", 0.0
		if d, ok := diskUsage[internalIP]; ok && d.Size > 0 {
			used := d.Size - d.Avail
			if used < 0 {
				used = 0
			}
			diskCapStr = humanBytes(d.Size)
			diskUsedStr = humanBytes(used)
			diskFreeStr = humanBytes(d.Avail)
			diskPercent = pct(used, d.Size)
		}
		out = append(out, map[string]interface{}{
			"name": n.Name, "status": status, "roles": roles,
			"version": n.Status.NodeInfo.KubeletVersion, "os": n.Status.NodeInfo.OSImage,
			"kernel": n.Status.NodeInfo.KernelVersion, "runtime": n.Status.NodeInfo.ContainerRuntimeVersion,
			"internalIP": internalIP, "pods": podCount,
			"cpuCapStr": fmt.Sprintf("%.0f", float64(cpuCap)/1000), "cpuUsedStr": fmt.Sprintf("%.2f", float64(cpuUsed)/1000),
			"memCapStr": humanBytes(memCap), "memUsedStr": humanBytes(memUsed),
			"cpuPercent": pct(cpuUsed, cpuCap), "memPercent": pct(memUsed, memCap),
			"diskCapStr": diskCapStr, "diskUsedStr": diskUsedStr, "diskFreeStr": diskFreeStr, "diskPercent": diskPercent,
			"age": ageString(n.CreationTimestamp.Format(time.RFC3339)),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		a, _ := out[i]["name"].(string)
		b, _ := out[j]["name"].(string)
		return a < b
	})
	c.JSON(http.StatusOK, gin.H{"items": out, "total": len(out)})
}

// namespaces 命名空间下拉列表
func namespaceList(c *gin.Context) {
	cl, err := getClients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	list, err := cl.Clientset.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	items := make([]string, 0, len(list.Items))
	for _, n := range list.Items {
		items = append(items, n.Name)
	}
	sort.Strings(items)
	c.JSON(http.StatusOK, gin.H{"items": items})
}

// nodeAction 节点运维：cordon / uncordon / drain
func nodeAction(c *gin.Context) {
	cl, err := getClients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	name := c.Param("name")
	action := c.Param("action")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	switch action {
	case "cordon", "uncordon":
		node, err := cl.Clientset.CoreV1().Nodes().Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			writeK8sError(c, err)
			return
		}
		node.Spec.Unschedulable = action == "cordon"
		_, err = cl.Clientset.CoreV1().Nodes().Update(ctx, node, metav1.UpdateOptions{})
		if err != nil {
			writeK8sError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "message": "节点已" + map[string]string{"cordon": "标记为不可调度", "uncordon": "恢复调度"}[action]})
	case "shutdown", "reboot":
		// 关机/重启：交给 node_ops.go 的 SSH 实现
		nodePower(c, name, action)
	case "ignore-alerts":
		// 一键忽略该节点产生的告警（Alertmanager silence）
		nodeIgnoreAlerts(c)
	case "unignore-alerts":
		// 取消忽略
		nodeUnignoreAlerts(c)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的操作"})
	}
}

func pct(used, cap int64) float64 {
	if cap <= 0 {
		return 0
	}
	v := float64(used) / float64(cap) * 100
	if v > 100 {
		v = 100
	}
	return float64(int(v*10)) / 10
}

func humanBytes(b int64) string {
	q := resource.NewQuantity(b, resource.BinarySI)
	// 用 GiB 展示
	gi := float64(b) / (1024 * 1024 * 1024)
	if gi >= 1 {
		return fmt.Sprintf("%.2f GiB", gi)
	}
	mi := float64(b) / (1024 * 1024)
	if mi >= 1 {
		return fmt.Sprintf("%.0f MiB", mi)
	}
	return q.String()
}
