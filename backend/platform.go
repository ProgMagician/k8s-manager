package main

// 本文件实现「平台管理」视图：对照企业级 K8s 平台的运营总览、合规插件、
// 违规项 Top5、证书管理与平台设置。所有数字都来自真实 K8s/监控接口，
// 不使用写死的演示数据。

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// platformViolation 是「存在违规/异常的问题」列表中的一项。
type platformViolation struct {
	Name     string `json:"name"`
	Level    string `json:"level"` // critical / warning / info
	Category string `json:"category"`
	Detail   string `json:"detail"`
	Count    int    `json:"count"`
}

// platformPlugin 是合规插件安装状态。
type platformPlugin struct {
	Name      string   `json:"name"`
	Installed bool     `json:"installed"`
	Detail    string   `json:"detail"`
	Keywords  []string `json:"keywords"`
}

// levelRank 用于把严重问题排到前面。
func levelRank(level string) int {
	switch level {
	case "critical":
		return 0
	case "warning":
		return 1
	default:
		return 2
	}
}

// collectPlatformAlerts 从 Prometheus 读取当前 firing 告警，并按 alertname 聚合。
// 已静默的告警仍然展示，但标为 info，避免把"预期告警"误报成违规。
func collectPlatformAlerts() ([]platformViolation, int, error) {
	var resp struct {
		Status string `json:"status"`
		Data   struct {
			Alerts []struct {
				State       string            `json:"state"`
				Labels      map[string]string `json:"labels"`
				Annotations map[string]string `json:"annotations"`
			} `json:"alerts"`
		} `json:"data"`
	}
	if err := doProm("/api/v1/alerts", nil, &resp); err != nil {
		return nil, 0, err
	}
	silencedSet := alertmanagerSilencedSet()
	grouped := map[string]*platformViolation{}
	total := 0
	for _, a := range resp.Data.Alerts {
		if a.State != "firing" {
			continue
		}
		total++
		name := a.Labels["alertname"]
		if name == "" {
			name = "未命名告警"
		}
		item, ok := grouped[name]
		if !ok {
			severity := a.Labels["severity"]
			if severity == "" {
				severity = "warning"
			}
			level := severity
			if silencedSet[amAlertKey(a.Labels)] {
				level = "info"
			}
			item = &platformViolation{
				Name: name, Level: level, Category: "监控告警",
				Detail: a.Annotations["summary"], Count: 0,
			}
			grouped[name] = item
		}
		item.Count++
	}
	items := make([]platformViolation, 0, len(grouped))
	for _, v := range grouped {
		items = append(items, *v)
	}
	sort.Slice(items, func(i, j int) bool {
		if levelRank(items[i].Level) != levelRank(items[j].Level) {
			return levelRank(items[i].Level) < levelRank(items[j].Level)
		}
		return items[i].Count > items[j].Count
	})
	return items, total, nil
}

// platformOverviewHandler GET /api/platform/overview
// 返回截图同款统计维度：项目/集群/节点/用户/角色/命名空间、资源用量、
// 合规插件、违规项 Top5。
func platformOverviewHandler(c *gin.Context) {
	cl, err := getClients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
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
	namespaces, _ := cl.Clientset.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	deployments, _ := cl.Clientset.AppsV1().Deployments("").List(ctx, metav1.ListOptions{})

	// 节点状态：Ready / NotReady / 其它
	readyNodes, notReadyNodes := 0, 0
	notReadyNames := []string{}
	for _, n := range nodes.Items {
		isReady := false
		for _, cond := range n.Status.Conditions {
			if cond.Type == corev1.NodeReady && cond.Status == corev1.ConditionTrue {
				isReady = true
			}
		}
		if isReady {
			readyNodes++
		} else {
			notReadyNodes++
			notReadyNames = append(notReadyNames, n.Name)
		}
	}

	// Pod 状态与 CPU/内存请求
	runningPods, otherPods := 0, 0
	var cpuCap, memCap, cpuReq, memReq int64
	for _, n := range nodes.Items {
		cpuCap += n.Status.Capacity.Cpu().MilliValue()
		memCap += n.Status.Capacity.Memory().Value()
	}
	for _, p := range pods.Items {
		if p.Status.Phase == corev1.PodRunning {
			runningPods++
		} else {
			otherPods++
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
	// metrics-server 可用时改用真实使用量，和总览页口径一致。
	cpuUsed, memUsed, metricsMode := cpuReq, memReq, "request"
	if cl.HasMetrics && cl.Metrics != nil {
		if mlist, e := cl.Metrics.MetricsV1beta1().NodeMetricses().List(ctx, metav1.ListOptions{}); e == nil {
			var cu, mu int64
			for _, m := range mlist.Items {
				cu += m.Usage.Cpu().MilliValue()
				mu += m.Usage.Memory().Value()
			}
			if cu > 0 || mu > 0 {
				cpuUsed, memUsed, metricsMode = cu, mu, "metrics-server"
			}
		}
	}

	// 合规插件：从真实 Deployment 名称判断组件是否已安装。
	pluginDefs := []struct {
		Name     string
		Keywords []string
	}{
		{"监控告警", []string{"prometheus", "grafana", "alertmanager"}},
		{"日志中心", []string{"elasticsearch", "kibana", "logstash"}},
		{"镜像仓库", []string{"harbor"}},
		{"AIOps 引擎", []string{"aiops"}},
		{"Web 安全", []string{"niubwaf", "coraza"}},
		{"管理平台", []string{"k8s-manager"}},
	}
	plugins := make([]platformPlugin, 0, len(pluginDefs))
	installedCount := 0
	for _, def := range pluginDefs {
		matched := []string{}
		if deployments != nil {
			for _, d := range deployments.Items {
				name := strings.ToLower(d.Name)
				for _, kw := range def.Keywords {
					if strings.Contains(name, kw) {
						matched = append(matched, d.Namespace+"/"+d.Name)
						break
					}
				}
			}
		}
		sort.Strings(matched)
		p := platformPlugin{Name: def.Name, Installed: len(matched) > 0, Keywords: def.Keywords}
		if p.Installed {
			installedCount++
			p.Detail = strings.Join(matched, ", ")
		} else {
			p.Detail = "未发现对应工作负载"
		}
		plugins = append(plugins, p)
	}

	// 违规项：告警 + NotReady 节点 + 非 Running Pod，取 Top5。
	violations, alertTotal, alertErr := collectPlatformAlerts()
	if notReadyNodes > 0 {
		violations = append(violations, platformViolation{
			Name: "节点 NotReady", Level: "critical", Category: "节点状态",
			Detail: strings.Join(notReadyNames, ", "), Count: notReadyNodes,
		})
	}
	if otherPods > 0 {
		violations = append(violations, platformViolation{
			Name: "容器组未运行", Level: "warning", Category: "工作负载",
			Detail: "非 Running 状态的 Pod，请结合事件中心排查", Count: otherPods,
		})
	}
	sort.Slice(violations, func(i, j int) bool {
		if levelRank(violations[i].Level) != levelRank(violations[j].Level) {
			return levelRank(violations[i].Level) < levelRank(violations[j].Level)
		}
		return violations[i].Count > violations[j].Count
	})
	top := violations
	if len(top) > 5 {
		top = top[:5]
	}
	if top == nil {
		top = []platformViolation{}
	}

	version := "unknown"
	if v, e := cl.Discovery.ServerVersion(); e == nil {
		version = v.GitVersion
	}
	nsCount := 0
	if namespaces != nil {
		nsCount = len(namespaces.Items)
	}

	c.JSON(http.StatusOK, gin.H{
		"version": version,
		"summary": gin.H{
			"projects": nsCount, "clusters": 1, "clusterVersion": version,
			"nodes": len(nodes.Items), "readyNodes": readyNodes, "notReadyNodes": notReadyNodes,
			"users": userCount(), "roles": len(rolesCatalog), "namespaces": nsCount,
		},
		"resources": gin.H{
			"cpuCapacity": cpuCap, "cpuUsed": cpuUsed,
			"cpuRequestPercent": pct(cpuReq, cpuCap), "cpuUsedPercent": pct(cpuUsed, cpuCap),
			"cpuCapacityStr": fmt.Sprintf("%.0f cores", float64(cpuCap)/1000),
			"cpuUsedStr":     fmt.Sprintf("%.2f cores", float64(cpuUsed)/1000),
			"memCapacity":    memCap, "memUsed": memUsed,
			"memRequestPercent": pct(memReq, memCap), "memUsedPercent": pct(memUsed, memCap),
			"memCapacityStr": humanBytes(memCap), "memUsedStr": humanBytes(memUsed),
			"metricsMode": metricsMode,
			"podsTotal":   len(pods.Items), "podsRunning": runningPods, "podsOther": otherPods,
		},
		"plugins": gin.H{
			"items": topPlugins(plugins), "total": len(plugins),
			"installed": installedCount, "missing": len(plugins) - installedCount,
		},
		"violations": gin.H{
			"items": top, "total": len(violations),
			"alertTotal": alertTotal,
		},
		"alertError": func() string {
			if alertErr != nil {
				return alertErr.Error()
			}
			return ""
		}(),
	})
}

// topPlugins 保证返回数组而非 null，前端 v-for 更稳。
func topPlugins(items []platformPlugin) []platformPlugin {
	if items == nil {
		return []platformPlugin{}
	}
	return items
}

// platformCert 是证书管理页的一条记录。
type platformCert struct {
	Namespace  string   `json:"namespace"`
	Name       string   `json:"name"`
	SecretType string   `json:"secretType"`
	Status     string   `json:"status"`
	StatusText string   `json:"statusText"`
	Expiry     string   `json:"expiry"`
	DaysLeft   int      `json:"daysLeft"`
	Issuer     string   `json:"issuer"`
	DNSNames   []string `json:"dnsNames"`
}

// certsHandler GET /api/certs：汇总全部 kubernetes.io/tls Secret 的证书有效期。
func certsHandler(c *gin.Context) {
	cl, err := getClients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	nsList, err := cl.Clientset.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	items := []platformCert{}
	expiring, expired := 0, 0
	for _, ns := range nsList.Items {
		secrets, e := cl.Clientset.CoreV1().Secrets(ns.Name).List(ctx, metav1.ListOptions{})
		if e != nil {
			continue
		}
		for _, s := range secrets.Items {
			if s.Type != corev1.SecretTypeTLS {
				continue
			}
			pemBytes, ok := s.Data["tls.crt"]
			if !ok {
				items = append(items, platformCert{
					Namespace: s.Namespace, Name: s.Name, SecretType: string(s.Type),
					Status: "warning", StatusText: "缺少 tls.crt", DNSNames: []string{},
				})
				continue
			}
			health := evalCert(pemBytes)
			exp, expErr := certExpiry(pemBytes)
			item := platformCert{
				Namespace: s.Namespace, Name: s.Name, SecretType: string(s.Type),
				Status: health.Status, StatusText: health.Text, DNSNames: []string{},
			}
			if expErr == nil {
				item.Expiry = exp.Format(time.RFC3339)
				item.DaysLeft = int(time.Until(exp).Hours() / 24)
				if item.DaysLeft < 0 {
					expired++
				} else if item.DaysLeft <= 30 {
					expiring++
				}
			}
			if block, _ := pem.Decode(pemBytes); block != nil {
				if cert, e := x509.ParseCertificate(block.Bytes); e == nil {
					item.DNSNames = cert.DNSNames
					item.Issuer = cert.Issuer.CommonName
				}
			}
			items = append(items, item)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].DaysLeft != items[j].DaysLeft {
			return items[i].DaysLeft < items[j].DaysLeft
		}
		return items[i].Namespace+items[i].Name < items[j].Namespace+items[j].Name
	})
	c.JSON(http.StatusOK, gin.H{
		"items": items, "total": len(items), "expiring": expiring, "expired": expired,
	})
}

// settingsHandler GET /api/settings：只读展示平台集成配置摘要，不返回任何密钥。
func settingsHandler(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}
	cl, _ := getClients()
	version := "unknown"
	if cl != nil {
		if v, e := cl.Discovery.ServerVersion(); e == nil {
			version = v.GitVersion
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"version": version,
		"auth": gin.H{
			"mode": "JWT + RBAC", "roles": rolesCatalog,
			"builtinAdmin": adminUser,
			"usersFile":    users.path,
		},
		"integrations": gin.H{
			"prometheus":   prometheusURL,
			"grafana":      grafanaURL,
			"alertmanager": alertmanagerURL,
			"harbor":       harborBase(),
			"aiops":        aiopsURL,
			"vmAgent":      vmAgentBase(),
			"elk":          envOr("ELASTICSEARCH_URL", "集群内 Elasticsearch"),
		},
		"audit":   gin.H{"file": auditFilePath(), "enabled": true},
		"storage": gin.H{"model": "Kubernetes API + JSON 文件（无独立数据库）"},
		"note":    "平台设置只展示非敏感配置；修改凭证请通过部署环境变量或用户管理页面。",
	})
}
