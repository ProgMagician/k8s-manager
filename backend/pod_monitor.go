package main

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

type podMetric struct {
	Current *float64         `json:"current"`
	Points  [][2]interface{} `json:"points"`
	Status  string           `json:"status"`
	Error   string           `json:"error,omitempty"`
}

type podWindow struct {
	Start, End int64
	Step       int64
	Range      bool
}

func parsePodWindow(q url.Values, now int64) (podWindow, error) {
	w := podWindow{End: now, Step: 60}
	parse := func(k string, def int64) (int64, error) {
		if q.Get(k) == "" {
			return def, nil
		}
		return strconv.ParseInt(q.Get(k), 10, 64)
	}
	var err error
	if w.End, err = parse("time", now); err != nil {
		return w, fmt.Errorf("time 必须为 Unix 秒")
	}
	if q.Get("start") != "" || q.Get("end") != "" {
		if q.Get("time") != "" || q.Get("start") == "" || q.Get("end") == "" {
			return w, fmt.Errorf("范围查询必须同时提供 start/end，不能混用 time")
		}
		w.Range = true
		if w.Start, err = parse("start", 0); err != nil {
			return w, fmt.Errorf("start 无效")
		}
		if w.End, err = parse("end", now); err != nil {
			return w, fmt.Errorf("end 无效")
		}
	}
	if w.Step, err = parse("step", 60); err != nil || w.Step < 15 || w.Step > 3600 {
		return w, fmt.Errorf("step 必须为 15–3600 秒")
	}
	if w.End <= 0 || w.End > now+60 || (w.Range && (w.Start <= 0 || w.Start >= w.End || w.End-w.Start > 7*86400 || (w.End-w.Start)/w.Step > 1440)) {
		return w, fmt.Errorf("时间范围无效：最多 7 天、1440 个间隔，不允许未来时间")
	}
	return w, nil
}

func podQueries(ns, pod string) map[string]string {
	base := fmt.Sprintf(`namespace=%q,pod=%q,job="kubelet",metrics_path="/metrics/cadvisor"`, ns, pod)
	business := base + `,container!="",container!="POD"`
	rate := func(metric, filter, keys string) string {
		return fmt.Sprintf(`sum(max by (%s) (rate(%s{%s}[5m])))`, keys, metric, filter)
	}
	network := base + `,container=~"POD|",interface="eth0"`
	// 当前集群 dm-0 与 sda 为同一 IO 的不同层级，只取实查的物理盘，不能相加。
	disk := business + `,device="/dev/sda"`
	return map[string]string{
		"cpuCores":    rate("container_cpu_usage_seconds_total", business+`,cpu="total"`, "namespace,pod,container,id"),
		"memoryBytes": fmt.Sprintf(`sum(max by(namespace,pod,container,id)(container_memory_working_set_bytes{%s}))`, business),
		"networkRx":   rate("container_network_receive_bytes_total", network, "namespace,pod,interface"),
		"networkTx":   rate("container_network_transmit_bytes_total", network, "namespace,pod,interface"),
		"diskRead":    rate("container_fs_reads_bytes_total", disk, "namespace,pod,container,id,device"),
		"diskWrite":   rate("container_fs_writes_bytes_total", disk, "namespace,pod,container,id,device"),
		"readIOPS":    rate("container_fs_reads_total", disk, "namespace,pod,container,id,device"),
		"writeIOPS":   rate("container_fs_writes_total", disk, "namespace,pod,container,id,device"),
	}
}

func podNumber(v interface{}) *float64 {
	n, err := strconv.ParseFloat(fmt.Sprint(v), 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return nil
	}
	return &n
}

func queryPodMetric(ctx context.Context, expr string, w podWindow) podMetric {
	m := podMetric{Status: "not_available", Points: make([][2]interface{}, 0)}
	params := url.Values{"query": {expr}, "time": {strconv.FormatInt(w.End, 10)}, "timeout": {"8s"}}
	path := "/api/v1/query"
	if w.Range {
		path = "/api/v1/query_range"
		params.Del("time")
		params.Set("start", strconv.FormatInt(w.Start, 10))
		params.Set("end", strconv.FormatInt(w.End, 10))
		params.Set("step", strconv.FormatInt(w.Step, 10))
	}
	var r struct {
		Status string `json:"status"`
		Data   struct {
			ResultType string `json:"resultType"`
			Result     []struct {
				Value  []interface{}   `json:"value"`
				Values [][]interface{} `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := doPromContext(ctx, path, params, &r); err != nil || r.Status != "success" {
		m.Status = "error"
		m.Error = "Prometheus 查询失败或超时"
		return m
	}
	expected := "vector"
	if w.Range {
		expected = "matrix"
	}
	if r.Data.ResultType != expected || len(r.Data.Result) > 1 {
		m.Status = "error"
		m.Error = "Prometheus 响应类型或序列数异常"
		return m
	}
	if len(r.Data.Result) == 0 {
		return m
	}
	result := r.Data.Result[0]
	values := result.Values
	if !w.Range {
		values = [][]interface{}{result.Value}
	}
	for _, v := range values {
		if len(v) != 2 {
			continue
		}
		n := podNumber(v[1])
		if n != nil {
			m.Status = "ok"
		}
		m.Points = append(m.Points, [2]interface{}{v[0], n})
	}
	// 范围末尾缺样本时不能把旧值冒充即时值。
	if len(values) > 0 {
		last := values[len(values)-1]
		if len(last) == 2 {
			ts := podNumber(last[0])
			if ts != nil && float64(w.End)-*ts <= float64(w.Step) {
				m.Current = podNumber(last[1])
			}
		}
	}
	return m
}

func monitorPod(c *gin.Context) {
	ns, pod := c.Param("namespace"), c.Param("name")
	if len(validation.IsDNS1123Label(ns)) != 0 || len(validation.IsDNS1123Subdomain(pod)) != 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "namespace 或 pod 名称无效"})
		return
	}
	w, err := parsePodWindow(c.Request.URL.Query(), time.Now().Unix())
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
	defer cancel()
	cl, err := getClients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "集群客户端不可用"})
		return
	}
	obj, err := cl.Clientset.CoreV1().Pods(ns).Get(ctx, pod, metav1.GetOptions{})
	if err != nil {
		status := http.StatusServiceUnavailable
		if apierrors.IsNotFound(err) {
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"error": "Pod 不存在或集群暂不可用"})
		return
	}
	metrics := make(map[string]podMetric)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for key, expr := range podQueries(ns, pod) {
		wg.Add(1)
		go func(key, expr string) {
			defer wg.Done()
			var m podMetric
			if obj.Spec.HostNetwork && (key == "networkRx" || key == "networkTx") {
				m = podMetric{Status: "not_available", Points: make([][2]interface{}, 0), Error: "hostNetwork 共享宿主网络，不能归属到单个 Pod"}
			} else {
				m = queryPodMetric(ctx, expr, w)
			}
			mu.Lock()
			metrics[key] = m
			mu.Unlock()
		}(key, expr)
	}
	wg.Wait()
	// 明确的 null/状态允许部分指标失败，不用节点数据或零补齐。
	c.JSON(http.StatusOK, gin.H{"namespace": ns, "pod": pod, "uid": obj.UID, "hostNetwork": obj.Spec.HostNetwork, "time": w.End, "start": w.Start, "step": w.Step, "metrics": metrics, "source": "kubelet /metrics/cadvisor", "scope": "CPU/内存：业务容器；速率：5分钟 rate；网络：infra（container 缺失或 POD）的 eth0，按接口 max 去重；hostNetwork 不可用；磁盘：业务容器 /dev/sda 物理层，不叠加 dm-0；IOPS 为每秒完成的读写次数，非请求数、非 PVC 容量；历史按 namespace/pod 名称，可能跨同名重建"})
}
