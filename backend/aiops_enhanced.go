package main

// aiops_enhanced.go —— AIOps 增强层（平台侧）
//
// 集群内的 AIOps 引擎负责「异常检测 + 告警归并 + 根因分析 + 健康评分」，
// 平台侧在它之上补齐运维闭环的其余能力：
//
//	1) 多源数据底座：指标 / 日志 / 事件 / 变更 统一成一条可互相跳转的时间线
//	2) 告警降噪：去重聚类 + 动态基线（用 ALERTS 历史算平均触发时长）+ 衍生告警识别
//	3) 根因定位：拓扑关联 + K8s 事件 + 告警 + 变更 组成证据链，按置信度排序
//	4) 容量预测：Prometheus 区间查询 + 线性回归 + 预计耗尽时间
//	5) 自动剧本：命中条件 → 低危自动执行 / 中高危人工确认 → 执行后自动验证
//	6) 知识沉淀：知识库 + ChatOps 问答（规则检索 + 实时集群事实）
//
// 设计原则：全部基于集群真实数据，不做假数据；任何分析都要给出证据与可跳转入口。

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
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

// ---------------- 通用结构 ----------------

// timelineItem 数据底座里的一条事件（指标/日志/事件/变更统一模型）
type timelineItem struct {
	TS       string       `json:"ts"`     // 发生时间
	Source   string       `json:"source"` // metric | log | event | change
	Level    string       `json:"level"`  // critical | warning | info
	Title    string       `json:"title"`
	Detail   string       `json:"detail,omitempty"`
	Resource string       `json:"resource,omitempty"` // 涉及的对象
	Link     *timelineRef `json:"link,omitempty"`     // 可跳转入口
}

// timelineRef 跳转引用：前端点一下就跳到对应页面并带上过滤条件
type timelineRef struct {
	Type  string `json:"type"`  // monitor | logs | events | topology | resource
	Path  string `json:"path"`  // 前端路由
	Label string `json:"label"` // 按钮文案
	Query string `json:"query,omitempty"`
}

// promAlert Prometheus 活跃告警
type promAlert struct {
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	State       string            `json:"state"`
	ActiveAt    time.Time         `json:"activeAt"`
	Value       string            `json:"value"`
}

// promActiveAlerts 取 Prometheus 当前活跃告警
func promActiveAlerts() ([]promAlert, error) {
	var r struct {
		Status string `json:"status"`
		Data   struct {
			Alerts []promAlert `json:"alerts"`
		} `json:"data"`
	}
	if err := doProm("/api/v1/alerts", nil, &r); err != nil {
		return nil, err
	}
	return r.Data.Alerts, nil
}

// promScalar 执行一条 PromQL，返回所有序列的求和（用于 sum() 语义的标量查询）
func promScalar(expr string) (float64, error) {
	params := url.Values{}
	params.Set("query", expr)
	var pv promVector
	if err := doProm("/api/v1/query", params, &pv); err != nil {
		return 0, err
	}
	sum := 0.0
	for _, r := range pv.Data.Result {
		if len(r.Value) < 2 {
			continue
		}
		v, err := strconv.ParseFloat(fmt.Sprint(r.Value[1]), 64)
		if err == nil {
			sum += v
		}
	}
	return sum, nil
}

// ---------------- API 1：多源数据底座时间线 ----------------

// aiopsTimelineHandler GET /api/aiops/timeline?hours=24
// 把指标告警 / K8s 事件 / ELK 日志 / 变更 合并成一条按时间倒序的运维时间线
func aiopsTimelineHandler(c *gin.Context) {
	hours, _ := strconv.Atoi(c.DefaultQuery("hours", "24"))
	if hours < 1 || hours > 168 {
		hours = 24
	}
	since := time.Now().Add(-time.Duration(hours) * time.Hour)

	items := []timelineItem{}
	sources := map[string]int{}

	// 1) 指标侧：Prometheus 活跃告警
	if alerts, err := promActiveAlerts(); err == nil {
		for _, a := range alerts {
			if a.State != "firing" {
				continue
			}
			ts := a.ActiveAt
			if ts.IsZero() {
				ts = time.Now()
			}
			if ts.Before(since) {
				continue
			}
			res := alertResource(a.Labels)
			items = append(items, timelineItem{
				TS: ts.Format(time.RFC3339), Source: "metric", Level: alertSeverity(a.Labels["severity"]),
				Title:    a.Labels["alertname"],
				Detail:   a.Annotations["summary"] + " " + a.Annotations["description"],
				Resource: res,
				Link:     &timelineRef{Type: "monitor", Path: "/monitoring", Label: "监控中心"},
			})
		}
	}

	// 2) 事件侧：K8s Warning 事件
	if evs, err := recentWarningEvents(since); err == nil {
		for _, e := range evs {
			items = append(items, timelineItem{
				TS: e.ts, Source: "event", Level: "warning",
				Title:    e.reason + " · " + e.object,
				Detail:   e.message,
				Resource: e.object,
				Link:     &timelineRef{Type: "events", Path: "/events", Label: "事件中心"},
			})
		}
	}

	// 3) 日志侧：ELK 最近的错误日志
	if hits, err := elkRecentErrorHits(20); err == nil {
		for _, h := range hits {
			items = append(items, timelineItem{
				TS: h.ts, Source: "log", Level: "warning",
				Title:    "日志错误 · " + h.ns + "/" + h.pod,
				Detail:   h.message,
				Resource: h.ns + "/" + h.pod,
				Link:     &timelineRef{Type: "logs", Path: "/logs", Label: "日志中心"},
			})
		}
	}

	// 4) 变更侧：Pod 重启 / 工作负载滚动更新 / 节点加入
	if chs, err := recentChanges(since); err == nil {
		items = append(items, chs...)
	}

	for _, it := range items {
		sources[it.Source]++
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].TS > items[j].TS })
	if len(items) > 300 {
		items = items[:300]
	}
	c.JSON(http.StatusOK, gin.H{
		"items": items, "total": len(items), "sources": sources,
		"since": since.Format(time.RFC3339), "hours": hours,
	})
}

// alertSeverity 归一化告警级别
func alertSeverity(s string) string {
	switch strings.ToLower(s) {
	case "critical":
		return "critical"
	case "warning", "warn":
		return "warning"
	default:
		return "info"
	}
}

// alertResource 从告警标签里拼出受影响对象
func alertResource(labels map[string]string) string {
	if v := labels["pod"]; v != "" {
		if ns := labels["namespace"]; ns != "" {
			return ns + "/" + v
		}
		return v
	}
	if v := labels["instance"]; v != "" {
		return v
	}
	if v := labels["node"]; v != "" {
		return v
	}
	return labels["alertname"]
}

// warnEvent K8s Warning 事件
type warnEvent struct {
	ts      string
	reason  string
	object  string
	message string
}

// recentWarningEvents 拉取最近的 K8s Warning 事件
func recentWarningEvents(since time.Time) ([]warnEvent, error) {
	cl, err := getClients()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	list, err := cl.Clientset.CoreV1().Events("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	out := []warnEvent{}
	for i := range list.Items {
		e := &list.Items[i]
		if e.Type != corev1.EventTypeWarning {
			continue
		}
		ts := e.LastTimestamp.Time
		if ts.IsZero() && !e.EventTime.IsZero() {
			ts = e.EventTime.Time
		}
		if ts.Before(since) {
			continue
		}
		obj := e.InvolvedObject.Kind + "/" + e.InvolvedObject.Name
		if e.InvolvedObject.Namespace != "" {
			obj = e.InvolvedObject.Namespace + "/" + e.InvolvedObject.Name
		}
		out = append(out, warnEvent{
			ts: ts.Format(time.RFC3339), reason: e.Reason, object: obj,
			message: trimEventText(e.Message),
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ts > out[j].ts })
	if len(out) > 60 {
		out = out[:60]
	}
	return out, nil
}

// elkHit 一条日志命中
type elkHit struct {
	ts      string
	ns      string
	pod     string
	node    string
	message string
}

// elkRecentErrorHits 从 ELK 取最近的错误日志
func elkRecentErrorHits(size int) ([]elkHit, error) {
	must := []interface{}{
		map[string]interface{}{
			"query_string": map[string]interface{}{
				"query": "message:(Error OR error OR ERROR OR fatal OR panic)",
			},
		},
	}
	boolQ := map[string]interface{}{
		"filter": []interface{}{
			map[string]interface{}{"range": map[string]interface{}{"@timestamp": map[string]interface{}{"gte": "now-6h"}}},
		},
		"must": must,
	}
	dsl := map[string]interface{}{
		"from": 0, "size": size,
		"sort":  []interface{}{map[string]interface{}{"@timestamp": map[string]interface{}{"order": "desc"}}},
		"query": map[string]interface{}{"bool": boolQ},
	}
	body, _ := json.Marshal(dsl)
	data, code, err := esDo("POST", "/"+esIndex+"/_search", body)
	if err != nil || code != http.StatusOK {
		return nil, fmt.Errorf("ELK 查询失败: %v (code=%d)", err, code)
	}
	var resp map[string]interface{}
	if e := json.Unmarshal(data, &resp); e != nil {
		return nil, e
	}
	out := []elkHit{}
	hitsObj, _ := resp["hits"].(map[string]interface{})
	hits, _ := hitsObj["hits"].([]interface{})
	for _, item := range hits {
		im, _ := item.(map[string]interface{})
		src, _ := im["_source"].(map[string]interface{})
		k8s, _ := src["kubernetes"].(map[string]interface{})
		ts := fmt.Sprint(src["@timestamp"])
		if len(ts) > 19 {
			ts = ts[:19]
		}
		out = append(out, elkHit{
			ts: ts, ns: fmt.Sprint(k8s["namespace_name"]), pod: fmt.Sprint(k8s["pod_name"]),
			node: fmt.Sprint(k8s["host"]), message: trimEventText(fmt.Sprint(src["message"])),
		})
	}
	return out, nil
}

// recentChanges 推导最近的变更事件（Pod 重启 / 滚动更新 / 节点加入）
func recentChanges(since time.Time) ([]timelineItem, error) {
	cl, err := getClients()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out := []timelineItem{}

	// Pod 容器重启
	pods, err := cl.Clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err == nil {
		for i := range pods.Items {
			p := &pods.Items[i]
			for _, cs := range p.Status.ContainerStatuses {
				t := cs.LastTerminationState.Terminated
				if t == nil || t.FinishedAt.IsZero() {
					continue
				}
				if t.FinishedAt.Time.Before(since) {
					continue
				}
				reason := t.Reason
				if reason == "" {
					reason = fmt.Sprintf("exit %d", t.ExitCode)
				}
				out = append(out, timelineItem{
					TS: t.FinishedAt.Time.Format(time.RFC3339), Source: "change", Level: "info",
					Title:    "容器重启 · " + p.Name,
					Detail:   fmt.Sprintf("容器 %s %s（重启 %d 次）", cs.Name, reason, cs.RestartCount),
					Resource: p.Namespace + "/" + p.Name,
					Link:     &timelineRef{Type: "topology", Path: "/topology", Label: "服务拓扑"},
				})
			}
		}
	}

	// 工作负载滚动更新（最新 ReplicaSet 的创建时间）
	rss, err := cl.Clientset.AppsV1().ReplicaSets("").List(ctx, metav1.ListOptions{})
	if err == nil {
		for i := range rss.Items {
			rs := &rss.Items[i]
			if rs.CreationTimestamp.Time.Before(since) {
				continue
			}
			owner := ""
			for _, or := range rs.OwnerReferences {
				if or.Kind == "Deployment" {
					owner = or.Name
				}
			}
			if owner == "" {
				continue
			}
			out = append(out, timelineItem{
				TS: rs.CreationTimestamp.Time.Format(time.RFC3339), Source: "change", Level: "info",
				Title:    "滚动更新 · " + owner,
				Detail:   fmt.Sprintf("新副本集 %s 已创建", rs.Name),
				Resource: rs.Namespace + "/" + owner,
				Link:     &timelineRef{Type: "topology", Path: "/topology", Label: "服务拓扑"},
			})
		}
	}

	// 节点加入集群
	nodes, err := cl.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err == nil {
		for i := range nodes.Items {
			n := &nodes.Items[i]
			if n.CreationTimestamp.Time.Before(since) {
				continue
			}
			out = append(out, timelineItem{
				TS: n.CreationTimestamp.Time.Format(time.RFC3339), Source: "change", Level: "info",
				Title:    "节点加入 · " + n.Name,
				Detail:   "新节点加入集群",
				Resource: n.Name,
				Link:     &timelineRef{Type: "resource", Path: "/nodes", Label: "节点管理"},
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TS > out[j].TS })
	return out, nil
}

// ---------------- API 2：告警降噪 ----------------

// alertCluster 告警簇（去重 + 聚类 + 动态基线）
type alertCluster struct {
	Alertname     string            `json:"alertname"`
	Severity      string            `json:"severity"`
	Count         int               `json:"count"`     // 该类告警条数
	Resources     []string          `json:"resources"` // 受影响对象
	FirstAt       string            `json:"firstAt"`
	LastAt        string            `json:"lastAt"`
	DurationMin   float64           `json:"durationMin"`   // 当前持续时长（分钟）
	BaselineMin   float64           `json:"baselineMin"`   // 动态基线：过去 7 天平均触发时长（分钟）
	Deviation     float64           `json:"deviation"`     // 当前时长 / 基线
	AboveBaseline bool              `json:"aboveBaseline"` // 是否显著高于基线
	Suppressed    int               `json:"suppressed"`    // 已被静默的条数
	DerivedCount  int               `json:"derivedCount"`  // 判定为衍生告警的条数
	Summary       string            `json:"summary"`
	Labels        map[string]string `json:"labels"`
}

// aiopsAlertsHandler GET /api/aiops/alerts
// 去重聚类 + 动态基线 + 衍生告警识别
func aiopsAlertsHandler(c *gin.Context) {
	alerts, err := promActiveAlerts()
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "获取告警失败: " + err.Error()})
		return
	}
	silenced := alertmanagerSilencedSet()

	type key struct{ name, severity string }
	groups := map[key][]promAlert{}
	for _, a := range alerts {
		k := key{a.Labels["alertname"], a.Labels["severity"]}
		groups[k] = append(groups[k], a)
	}

	clusters := []alertCluster{}
	for k, list := range groups {
		cl := alertCluster{Alertname: k.name, Severity: k.severity, Labels: map[string]string{}}
		seenRes := map[string]bool{}
		first, last := time.Now(), time.Time{}
		for _, a := range list {
			if a.ActiveAt.After(last) {
				last = a.ActiveAt
			}
			if a.ActiveAt.Before(first) {
				first = a.ActiveAt
			}
			res := alertResource(a.Labels)
			if !seenRes[res] {
				seenRes[res] = true
				cl.Resources = append(cl.Resources, res)
			}
			if silenced[amAlertKey(a.Labels)] {
				cl.Suppressed++
			}
			if s := a.Annotations["summary"]; s != "" && cl.Summary == "" {
				cl.Summary = s
			}
			for _, lk := range []string{"severity", "namespace", "job", "cluster"} {
				if v, ok := a.Labels[lk]; ok && v != "" {
					cl.Labels[lk] = v
				}
			}
		}
		cl.Count = len(list)
		cl.FirstAt = first.Format(time.RFC3339)
		cl.LastAt = last.Format(time.RFC3339)
		cl.DurationMin = math.Round(time.Since(last).Minutes())
		// 动态基线：该告警过去 7 天的平均触发时长（分钟）
		if base, err := alertBaselineMinutes(k.name); err == nil {
			cl.BaselineMin = math.Round(base)
			if base > 0 {
				cl.Deviation = math.Round((cl.DurationMin/base)*10) / 10
				cl.AboveBaseline = cl.DurationMin > base*2
			}
		}
		clusters = append(clusters, cl)
	}

	// 衍生告警识别：同一对象上，其它告警视为该对象主告警的衍生
	byRes := map[string][]string{}
	for _, cl := range clusters {
		for _, r := range cl.Resources {
			byRes[r] = append(byRes[r], cl.Alertname)
		}
	}
	for i := range clusters {
		for _, r := range clusters[i].Resources {
			if len(byRes[r]) > 1 {
				clusters[i].DerivedCount += len(byRes[r]) - 1
			}
		}
	}

	sort.SliceStable(clusters, func(i, j int) bool {
		if clusters[i].Count != clusters[j].Count {
			return clusters[i].Count > clusters[j].Count
		}
		return clusters[i].Alertname < clusters[j].Alertname
	})

	raw := len(alerts)
	c.JSON(http.StatusOK, gin.H{
		"clusters": clusters,
		"rawCount": raw, "clusterCount": len(clusters),
		"compressRate": compressRate(raw, len(clusters)),
	})
}

// alertBaselineMinutes 计算某告警过去 7 天的平均触发时长（分钟）
// 用 avg 而不是 sum：同一 alertname 会有多条序列（每个实例一条），
// 求和会把基线放大好几倍，失去可比性；取各实例的平均触发占比才有意义。
func alertBaselineMinutes(alertname string) (float64, error) {
	expr := fmt.Sprintf(`avg(avg_over_time(ALERTS{alertname=%q,alertstate="firing"}[7d]))`, alertname)
	ratio, err := promScalar(expr)
	if err != nil {
		return 0, err
	}
	return ratio * 7 * 24 * 60, nil
}

// compressRate 计算降噪率
func compressRate(raw, clustered int) float64 {
	if raw <= 0 {
		return 0
	}
	return math.Round((1-float64(clustered)/float64(raw))*1000) / 10
}

// ---------------- API 3：根因定位 ----------------

// evidence 一条根因证据
type evidence struct {
	Kind   string `json:"kind"` // alert | event | change | topology
	TS     string `json:"ts"`
	Source string `json:"source"`
	Text   string `json:"text"`
	Weight int    `json:"weight"`
}

// rootCause 根因候选
type rootCause struct {
	Resource   string       `json:"resource"`
	Kind       string       `json:"kind"`
	Namespace  string       `json:"namespace"`
	Name       string       `json:"name"`
	Severity   string       `json:"severity"`
	Confidence int          `json:"confidence"` // 0-100
	Summary    string       `json:"summary"`
	Evidence   []evidence   `json:"evidence"`
	Advice     string       `json:"advice"`
	Link       *timelineRef `json:"link,omitempty"`
}

// aiopsRootCauseHandler GET /api/aiops/rootcause
// 证据链 = 告警 + K8s 事件 + 变更 + 拓扑关联
func aiopsRootCauseHandler(c *gin.Context) {
	cl, err := getClients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	alerts, _ := promActiveAlerts()
	silenced := alertmanagerSilencedSet()
	events, _ := recentWarningEvents(time.Now().Add(-24 * time.Hour))

	candidates := map[string]*rootCause{}
	get := func(ns, kind, name string) *rootCause {
		key := ns + "/" + kind + "/" + name
		if c, ok := candidates[key]; ok {
			return c
		}
		c := &rootCause{
			Resource: ns + "/" + name, Kind: kind, Namespace: ns, Name: name,
			Severity: "warning", Evidence: []evidence{},
			Link: &timelineRef{Type: "topology", Path: "/topology", Label: "服务拓扑"},
		}
		candidates[key] = c
		return c
	}
	// 对象名可能没有命名空间（节点），做一次归并
	findByName := func(name string) *rootCause {
		for _, c := range candidates {
			if c.Name == name {
				return c
			}
		}
		return nil
	}

	// 1) 异常 Pod
	pods, _ := cl.Clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	for i := range pods.Items {
		p := &pods.Items[i]
		if p.Status.Phase == corev1.PodRunning && podReady(p) {
			continue
		}
		if p.Status.Phase == corev1.PodSucceeded {
			continue
		}
		c := get(p.Namespace, "Pod", p.Name)
		reason := ""
		for _, cs := range p.Status.ContainerStatuses {
			if cs.State.Waiting != nil {
				reason = cs.State.Waiting.Reason
				break
			}
			if t := cs.LastTerminationState.Terminated; t != nil && t.Reason == "OOMKilled" {
				reason = "OOMKilled"
			}
		}
		if reason == "" {
			reason = string(p.Status.Phase)
		}
		c.Summary = "Pod " + reason
		if reason == "OOMKilled" || reason == "CrashLoopBackOff" || reason == "Failed" {
			c.Severity = "critical"
		}
		c.Evidence = append(c.Evidence, evidence{
			Kind: "topology", TS: time.Now().Format(time.RFC3339), Source: "kubelet",
			Text:   fmt.Sprintf("Pod 状态 %s，容器原因 %s，节点 %s", p.Status.Phase, reason, p.Spec.NodeName),
			Weight: 40,
		})
		c.Advice = podAdvice(reason, p)
	}

	// 2) 异常节点
	nodes, _ := cl.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	for i := range nodes.Items {
		n := &nodes.Items[i]
		ready := false
		for _, cond := range n.Status.Conditions {
			if cond.Type == corev1.NodeReady {
				ready = cond.Status == corev1.ConditionTrue
			}
		}
		if ready {
			continue
		}
		c := get("", "Node", n.Name)
		c.Severity = "critical"
		c.Summary = "节点 NotReady"
		c.Evidence = append(c.Evidence, evidence{
			Kind: "topology", TS: time.Now().Format(time.RFC3339), Source: "kubelet",
			Text: "节点 Ready=False，kubelet 停止上报", Weight: 45,
		})
		c.Advice = "SSH 到该节点检查 kubelet 与容器运行时（systemctl status kubelet / crictl info），确认磁盘与网络"
	}

	// 3) 告警证据（按对象挂到候选上）
	for _, a := range alerts {
		if a.State != "firing" {
			continue
		}
		name := a.Labels["pod"]
		if name == "" {
			name = a.Labels["instance"]
		}
		if name == "" {
			name = a.Labels["node"]
		}
		if name == "" {
			continue
		}
		c := findByName(name)
		if c == nil {
			// 没有对应异常对象的告警，单独成一条
			ns := a.Labels["namespace"]
			c = get(ns, "Alert", name)
			c.Summary = "告警 " + a.Labels["alertname"]
			c.Severity = alertSeverity(a.Labels["severity"])
			c.Advice = "在监控中心查看该告警的指标曲线与历史触发情况"
		}
		w := 25
		if silenced[amAlertKey(a.Labels)] {
			w = 5
		}
		c.Evidence = append(c.Evidence, evidence{
			Kind: "alert", TS: a.ActiveAt.Format(time.RFC3339), Source: "Prometheus",
			Text:   a.Labels["alertname"] + "：" + a.Annotations["summary"],
			Weight: w,
		})
	}

	// 4) K8s 事件证据
	for _, e := range events {
		name := e.object
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		c := findByName(name)
		if c == nil {
			continue
		}
		c.Evidence = append(c.Evidence, evidence{
			Kind: "event", TS: e.ts, Source: "kube-events",
			Text:   e.reason + "：" + e.message,
			Weight: 20,
		})
	}

	// 5) 变更证据（Pod 重启）
	changes, _ := recentChanges(time.Now().Add(-24 * time.Hour))
	for _, ch := range changes {
		if ch.Source != "change" {
			continue
		}
		name := ch.Resource
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		c := findByName(name)
		if c == nil {
			continue
		}
		c.Evidence = append(c.Evidence, evidence{
			Kind: "change", TS: ch.TS, Source: "变更", Text: ch.Title + " · " + ch.Detail, Weight: 30,
		})
	}

	out := []*rootCause{}
	for _, c := range candidates {
		if len(c.Evidence) == 0 {
			continue
		}
		sum := 0
		for _, e := range c.Evidence {
			sum += e.Weight
		}
		c.Confidence = int(math.Min(99, float64(sum)))
		sort.SliceStable(c.Evidence, func(i, j int) bool { return c.Evidence[i].Weight > c.Evidence[j].Weight })
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Confidence != out[j].Confidence {
			return out[i].Confidence > out[j].Confidence
		}
		return out[i].Resource < out[j].Resource
	})
	if len(out) > 20 {
		out = out[:20]
	}
	c.JSON(http.StatusOK, gin.H{"candidates": out, "total": len(out)})
}

// podReady 判断 Pod 是否就绪
func podReady(p *corev1.Pod) bool {
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

// podAdvice 按容器原因给出建议
func podAdvice(reason string, p *corev1.Pod) string {
	switch reason {
	case "OOMKilled":
		return "容器被 OOM 杀掉：调大 memory limit 或优化内存占用；同时检查 limit 是否为 0（无限制）"
	case "CrashLoopBackOff":
		return "容器反复崩溃：到日志中心看该 Pod 最近日志，配合 describe 事件定位崩溃原因"
	case "ImagePullBackOff", "ErrImagePull", "InvalidImageName":
		return "镜像拉取失败：确认镜像名/Tag 是否存在、私有仓库凭据与网络策略是否正常"
	case "Pending", "ContainerCreating":
		return "调度或容器创建中：检查节点资源、存储卷挂载与镜像拉取速度"
	case "Failed":
		return "Pod 已失败：查看上一个容器的退出码与日志，必要时删除 Pod 让控制器重建"
	default:
		return "查看该 Pod 的事件与日志（顶栏「日志中心」/「事件中心」可跳转）"
	}
}
