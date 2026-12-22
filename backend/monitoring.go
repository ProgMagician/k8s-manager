package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// =============================================================================
// 监控模块：把 Prometheus / node-exporter 的数据接进管理平台
//
// 设计原则：
//   1. 后端代理 Prometheus，前端不直接访问，避免跨域与凭证暴露；
//   2. 不调用需要密码的 Grafana API —— 面板信息从服务器本地的面板 JSON 读取；
//   3. 所有地址可用环境变量覆盖，便于将来迁移到别的机器。
// =============================================================================

// 监控栈地址（可用环境变量覆盖）
// 用 Service ClusterIP 而非节点 IP：ClusterIP 经 kube-proxy 转发，不绑定某一台节点，
// master01 关机或管理平台切到其它节点时监控接口仍可用（HA 场景必需）。
var (
	prometheusURL   = envOr("PROMETHEUS_URL", "http://10.96.0.10:9090")
	grafanaURL      = envOr("GRAFANA_URL", "http://10.96.0.12:80")
	alertmanagerURL = envOr("ALERTMANAGER_URL", "http://10.96.0.11:9093")
	nodeMonitorDir  = envOr("NODE_MONITOR_DIR", "/opt/node-monitor")
)

// envOr 读环境变量，为空则用默认值
func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// 带超时的 HTTP 客户端，避免监控端点卡住时拖垮平台
var monitorHTTP = &http.Client{Timeout: 10 * time.Second}

// ---------- Prometheus API 响应结构 ----------

type promVector struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Metric map[string]string `json:"metric"`
			Value  []interface{}     `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

type promRules struct {
	Status string `json:"status"`
	Data   struct {
		Groups []struct {
			Name  string `json:"name"`
			Rules []struct {
				Name        string            `json:"name"`
				State       string            `json:"state"`
				Health      string            `json:"health"`
				Expr        string            `json:"expr"`
				Labels      map[string]string `json:"labels"`
				Annotations map[string]string `json:"annotations"`
			} `json:"rules"`
		} `json:"groups"`
	} `json:"data"`
}

type promTargets struct {
	Status string `json:"status"`
	Data   struct {
		ActiveTargets []struct {
			Labels     map[string]string `json:"labels"`
			ScrapeURL  string            `json:"scrapeUrl"`
			Health     string            `json:"health"`
			LastError  string            `json:"lastError"`
			LastScrape string            `json:"lastScrape"`
		} `json:"activeTargets"`
	} `json:"data"`
}

// doProm 请求 Prometheus 并解析 JSON 到 out
func doProm(path string, params url.Values, out interface{}) error {
	return doPromContext(context.Background(), path, params, out)
}

func doPromContext(ctx context.Context, path string, params url.Values, out interface{}) error {
	u := strings.TrimRight(prometheusURL, "/") + path
	if params != nil {
		u += "?" + params.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := monitorHTTP.Do(req)
	if err != nil {
		return fmt.Errorf("请求 Prometheus 失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Prometheus 返回 HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// amAlert 是 Alertmanager /api/v2/alerts 里单条告警的最小结构，
// 只需要 alertname 标签和状态（active / suppressed / unprocessed）。
type amAlert struct {
	Labels map[string]string `json:"labels"`
	Status struct {
		State string `json:"state"` // active=未静默, suppressed=已静默
	} `json:"status"`
}

// alertmanagerSilencedSet 返回"已静默告警"的键集合。
// 键用 alertname + 关键标签拼成，用来和 Prometheus 的活动告警对应。
// 注意：Alertmanager 的静默只影响通知，不改变 Prometheus 的 firing 状态，
// 所以这里单独查一次，让页面能标注"这条是预期已静默的告警"。
func alertmanagerSilencedSet() map[string]bool {
	result := make(map[string]bool)
	var alerts []amAlert
	resp, err := monitorHTTP.Get(strings.TrimRight(alertmanagerURL, "/") + "/api/v2/alerts")
	if err != nil {
		return result // Alertmanager 暂时不可用时，宁可不标注，不影响主流程
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return result
	}
	if err := json.NewDecoder(resp.Body).Decode(&alerts); err != nil {
		return result
	}
	for _, a := range alerts {
		if a.Status.State == "suppressed" {
			// 用 alertname + node/pod/daemonset/job 里第一个非空值做键，
			// 和下面 monitorActiveAlerts 里的拼接规则保持一致
			result[amAlertKey(a.Labels)] = true
		}
	}
	return result
}

// amAlertKey 生成告警的匹配键：alertname + 一个最能区分实例的标签值
func amAlertKey(labels map[string]string) string {
	name := labels["alertname"]
	for _, k := range []string{"node", "pod", "daemonset", "job", "instance"} {
		if v := labels[k]; v != "" {
			return name + "|" + k + "=" + v
		}
	}
	return name
}

// promQuery 执行一条 PromQL，返回 instance -> float64 的映射
func promQuery(expr string) (map[string]float64, error) {
	params := url.Values{}
	params.Set("query", expr)
	var pv promVector
	if err := doProm("/api/v1/query", params, &pv); err != nil {
		return nil, err
	}
	result := make(map[string]float64)
	for _, r := range pv.Data.Result {
		inst := r.Metric["instance"]
		if inst == "" {
			inst = r.Metric["nodename"]
		}
		if inst == "" || len(r.Value) < 2 {
			continue
		}
		v, err := strconv.ParseFloat(fmt.Sprint(r.Value[1]), 64)
		if err == nil {
			result[inst] = v
		}
	}
	return result, nil
}

// nodeNameMap 从 K8s 取 InternalIP -> 节点名，让展示更友好
func nodeNameMap() map[string]string {
	m := make(map[string]string)
	cl, err := getClients()
	if err != nil {
		return m
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	nodes, err := cl.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return m
	}
	for _, n := range nodes.Items {
		for _, a := range n.Status.Addresses {
			if a.Type == corev1.NodeInternalIP {
				m[a.Address] = n.Name
			}
		}
	}
	return m
}

// ---------- API 1：监控栈概览 ----------

func monitorOverview(c *gin.Context) {
	up, _ := promQuery(`up{job="node-exporter"}`)
	var pr promRules
	_ = doProm("/api/v1/rules", nil, &pr)

	ruleCount, firing := 0, 0
	for _, g := range pr.Data.Groups {
		for _, r := range g.Rules {
			ruleCount++
			if r.State == "firing" {
				firing++
			}
		}
	}

	online := 0
	for _, v := range up {
		if v == 1 {
			online++
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"prometheus":        strings.TrimRight(prometheusURL, "/"),
		"grafana":           strings.TrimRight(grafanaURL, "/"),
		"alertmanager":      strings.TrimRight(alertmanagerURL, "/"),
		"nodeExporterUp":    online,
		"nodeExporterTotal": len(up),
		"alertRules":        ruleCount,
		"firing":            firing,
		"reachable":         pr.Status == "success",
	})
}

// ---------- API 2：告警规则列表 ----------

func monitorAlerts(c *gin.Context) {
	var pr promRules
	if err := doProm("/api/v1/rules", nil, &pr); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}

	type alertItem struct {
		Group       string            `json:"group"`
		Name        string            `json:"name"`
		State       string            `json:"state"`
		Health      string            `json:"health"`
		Severity    string            `json:"severity"`
		Summary     string            `json:"summary"`
		Description string            `json:"description"`
		Expr        string            `json:"expr"`
		Labels      map[string]string `json:"labels"`
	}
	items := make([]alertItem, 0)
	for _, g := range pr.Data.Groups {
		for _, r := range g.Rules {
			severity := r.Labels["severity"]
			if severity == "" {
				severity = "info"
			}
			items = append(items, alertItem{
				Group:       g.Name,
				Name:        r.Name,
				State:       r.State,
				Health:      r.Health,
				Severity:    severity,
				Summary:     r.Annotations["summary"],
				Description: r.Annotations["description"],
				Expr:        r.Expr,
				Labels:      r.Labels,
			})
		}
	}
	// firing 排前面，其次按组名
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].State != items[j].State {
			return items[i].State == "firing"
		}
		return items[i].Group < items[j].Group
	})
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items)})
}

// ---------- API 2b：活动告警实例（当前正在 firing 的具体告警）----------

func monitorActiveAlerts(c *gin.Context) {
	var resp struct {
		Status string `json:"status"`
		Data   struct {
			Alerts []struct {
				State       string            `json:"state"`
				Name        string            `json:"name"`
				Labels      map[string]string `json:"labels"`
				Annotations map[string]string `json:"annotations"`
				StartsAt    string            `json:"startsAt"`
				Value       string            `json:"value"`
			} `json:"alerts"`
		} `json:"data"`
	}
	if err := doProm("/api/v1/alerts", nil, &resp); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	type activeItem struct {
		Name        string `json:"name"`
		Severity    string `json:"severity"`
		Instance    string `json:"instance"`
		Summary     string `json:"summary"`
		Description string `json:"description"`
		StartsAt    string `json:"startsAt"`
		Silenced    bool   `json:"silenced"` // 是否已在 Alertmanager 静默（预期告警）
	}
	// 查一次 Alertmanager 的静默状态，用来给活动告警打标
	silencedSet := alertmanagerSilencedSet()
	items := make([]activeItem, 0)
	silencedCount := 0
	for _, a := range resp.Data.Alerts {
		if a.State != "firing" {
			continue
		}
		inst := a.Labels["instance"]
		if inst == "" {
			inst = a.Labels["namespace"]
		}
		if inst == "" {
			inst = a.Labels["job"]
		}
		isSilenced := silencedSet[amAlertKey(a.Labels)]
		if isSilenced {
			silencedCount++
		}
		items = append(items, activeItem{
			Name:        a.Labels["alertname"],
			Severity:    a.Labels["severity"],
			Instance:    inst,
			Summary:     a.Annotations["summary"],
			Description: a.Annotations["description"],
			StartsAt:    a.StartsAt,
			Silenced:    isSilenced,
		})
	}
	// 未静默的排前面，其次 severity，再按名字
	sort.Slice(items, func(i, j int) bool {
		if items[i].Silenced != items[j].Silenced {
			return !items[i].Silenced
		}
		if items[i].Severity != items[j].Severity {
			return items[i].Severity == "critical"
		}
		return items[i].Name < items[j].Name
	})
	c.JSON(http.StatusOK, gin.H{
		"items":     items,
		"total":     len(items),
		"silenced":  silencedCount,
		"realCount": len(items) - silencedCount, // 真正需要关注的告警数
	})
}

// ---------- API 3：节点实时指标 ----------

func monitorNodeMetrics(c *gin.Context) {
	queries := map[string]string{
		"cpu":  `100 - (avg by(instance)(rate(node_cpu_seconds_total{mode="idle",job="node-exporter"}[5m])) * 100)`,
		"mem":  `(1 - node_memory_MemAvailable_bytes{job="node-exporter"} / node_memory_MemTotal_bytes{job="node-exporter"}) * 100`,
		"load": `node_load5{job="node-exporter"} / count by(instance)(node_cpu_seconds_total{job="node-exporter",mode="idle"})`,
		"disk": `(1 - node_filesystem_avail_bytes{job="node-exporter",mountpoint="/",fstype!~"tmpfs|ramfs"} / node_filesystem_size_bytes{job="node-exporter",mountpoint="/",fstype!~"tmpfs|ramfs"}) * 100`,
		"up":   `up{job="node-exporter"}`,
	}
	values := map[string]map[string]float64{}
	var firstErr error
	for k, expr := range queries {
		v, err := promQuery(expr)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		values[k] = v
	}
	if len(values["up"]) == 0 && firstErr != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": firstErr.Error()})
		return
	}

	names := nodeNameMap()
	type nodeMetric struct {
		Instance string  `json:"instance"`
		NodeName string  `json:"nodeName"`
		IP       string  `json:"ip"`
		CPU      float64 `json:"cpu"`
		Mem      float64 `json:"mem"`
		Load     float64 `json:"load"`
		Disk     float64 `json:"disk"`
		Up       bool    `json:"up"`
	}
	items := make([]nodeMetric, 0, len(values["up"]))
	for inst, upv := range values["up"] {
		ip := strings.Split(inst, ":")[0]
		name := names[ip]
		if name == "" {
			name = ip
		}
		items = append(items, nodeMetric{
			Instance: inst, NodeName: name, IP: ip,
			CPU: values["cpu"][inst], Mem: values["mem"][inst],
			Load: values["load"][inst], Disk: values["disk"][inst],
			Up: upv == 1,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].NodeName < items[j].NodeName })
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items)})
}

// ---------- API 4：采集目标状态 ----------

func monitorTargets(c *gin.Context) {
	var pt promTargets
	if err := doProm("/api/v1/targets", nil, &pt); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	type targetItem struct {
		Job        string `json:"job"`
		Instance   string `json:"instance"`
		Endpoint   string `json:"endpoint"`
		Health     string `json:"health"`
		LastError  string `json:"lastError"`
		LastScrape string `json:"lastScrape"`
	}
	items := make([]targetItem, 0)
	for _, t := range pt.Data.ActiveTargets {
		job := t.Labels["job"]
		if job != "node-exporter" {
			continue
		}
		items = append(items, targetItem{
			Job: job, Instance: t.Labels["instance"], Endpoint: t.ScrapeURL,
			Health: t.Health, LastError: t.LastError, LastScrape: t.LastScrape,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Instance < items[j].Instance })
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items)})
}

// ---------- API 5：模板库（读取 /opt/node-monitor）----------

var templateDesc = map[string]string{
	"node-exporter-servicemonitor.yaml": "采集配置：告诉 Prometheus 抓哪些节点、多久抓一次（逐行中文注释）",
	"node-exporter-alert-rules.yaml":    "告警规则：6 条节点异常判定（离线/CPU/内存/磁盘/负载）",
	"dashboard-import.json":             "面板定义：Node Exporter Full（28 张图，已绑定本集群数据源）",
	"dashboard-payload.json":            "面板导入载荷：供 Grafana API 导入的包装结构",
	"import-dashboard.sh":               "面板导入脚本：带中文注释，可重复执行",
	"verify.sh":                         "验证脚本：检查采集与告警是否生效",
}

func monitorTemplates(c *gin.Context) {
	entries, err := os.ReadDir(nodeMonitorDir)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "模板目录不存在: " + nodeMonitorDir})
		return
	}
	type tpl struct {
		Name    string `json:"name"`
		Desc    string `json:"desc"`
		Size    int64  `json:"size"`
		Source  string `json:"source"` // built-in / custom
		Custom  bool   `json:"custom"`
		ModTime string `json:"modTime,omitempty"`
	}
	items := make([]tpl, 0)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := filepath.Ext(e.Name())
		if ext != ".yaml" && ext != ".sh" && ext != ".json" {
			continue
		}
		info, _ := e.Info()
		items = append(items, tpl{
			Name: e.Name(), Desc: templateDesc[e.Name()],
			Size: info.Size(), Source: "built-in",
		})
	}
	// 合并自定义模板目录（custom/ 子目录，与内置物理隔离）；.desc 旁文件被后缀过滤天然排除
	customDir := customTplDir()
	if customEntries, err := os.ReadDir(customDir); err == nil {
		for _, e := range customEntries {
			if e.IsDir() {
				continue
			}
			ext := strings.ToLower(filepath.Ext(e.Name()))
			if ext != ".yaml" && ext != ".yml" && ext != ".json" && ext != ".sh" {
				continue
			}
			info, _ := e.Info()
			items = append(items, tpl{
				Name: e.Name(), Desc: readTplSideDesc(customDir, e.Name()),
				Size: info.Size(), Source: "custom", Custom: true,
				ModTime: info.ModTime().Format("2006-01-02 15:04"),
			})
		}
	}
	// 自定义在前，方便刚导入的模板一眼看到
	sort.Slice(items, func(i, j int) bool {
		if items[i].Custom != items[j].Custom {
			return items[i].Custom
		}
		return items[i].Name < items[j].Name
	})
	builtinN, customN := 0, 0
	for _, it := range items {
		if it.Custom {
			customN++
		} else {
			builtinN++
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"items": items, "dir": nodeMonitorDir, "customDir": customDir,
		"builtin": builtinN, "custom": customN, "total": len(items),
	})
}

func monitorTemplateContent(c *gin.Context) {
	name := filepath.Base(c.Param("name")) // 防止路径穿越
	if name == "." || name == "/" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效文件名"})
		return
	}
	// 先查内置目录，再查自定义目录（source 告诉前端它是内置还是自定义）
	path := filepath.Join(nodeMonitorDir, name)
	source := "built-in"
	if _, err := os.Stat(path); err != nil {
		path = filepath.Join(customTplDir(), name)
		source = "custom"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "读取模板失败: " + err.Error()})
		return
	}
	desc := templateDesc[name]
	if source == "custom" {
		desc = readTplSideDesc(customTplDir(), name)
	}
	c.JSON(http.StatusOK, gin.H{
		"name":    name,
		"desc":    desc,
		"source":  source,
		"content": string(data),
	})
}

// ---------- API 6：面板清单（从本地面板 JSON 解析，无需 Grafana 密码）----------

func monitorDashboards(c *gin.Context) {
	path := filepath.Join(nodeMonitorDir, "dashboard-import.json")
	data, err := os.ReadFile(path)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "面板定义不存在"})
		return
	}
	var dash struct {
		Title  string `json:"title"`
		UID    string `json:"uid"`
		Panels []struct {
			Title string `json:"title"`
			Type  string `json:"type"`
		} `json:"panels"`
	}
	if err := json.Unmarshal(data, &dash); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "面板解析失败"})
		return
	}
	panels := make([]gin.H, 0, len(dash.Panels))
	for _, p := range dash.Panels {
		if p.Title == "" {
			continue
		}
		panels = append(panels, gin.H{"title": p.Title, "type": p.Type})
	}
	c.JSON(http.StatusOK, gin.H{
		"title":  dash.Title,
		"uid":    dash.UID,
		"url":    strings.TrimRight(grafanaURL, "/") + "/d/" + dash.UID,
		"panels": panels,
		"total":  len(panels),
	})
}

// ---------- API 7：组件健康状态 ----------

func monitorHealth(c *gin.Context) {
	check := func(base, path string) string {
		u := strings.TrimRight(base, "/") + path
		resp, err := monitorHTTP.Get(u)
		if err != nil {
			return "unreachable"
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		if resp.StatusCode < 500 {
			return "ok"
		}
		return "error"
	}
	c.JSON(http.StatusOK, gin.H{
		"prometheus":   check(prometheusURL, "/-/ready"),
		"grafana":      check(grafanaURL, "/api/health"),
		"alertmanager": check(alertmanagerURL, "/-/ready"),
	})
}
