package main

// =============================================================================
// 融合能力层：把《安迪苏云原生平台交流 V1.5》《边缘计算方案》《全栈容灾方案》
// 三份材料中的平台理念落地为本管理平台可查看、可追溯的功能。
//
// 设计原则：
//   1. 实测值只来自 Kubernetes API / Prometheus / Harbor / 备份目录 / etcd；
//   2. 文档里的目标值（RTO/RPO、站点规划、组件清单）单独放在 config/fusion-config.json，
//      页面明确标注「文档规划值/待现场确认」，绝不伪装成实测数据；
//   3. 所有新增写操作双留痕：平台审计 audit.jsonl + 融合活动 fusion-activities.jsonl。
// =============================================================================

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ---------- 配置结构（文档规划值） ----------

type fusionDocRef struct {
	Doc     string `json:"doc"`
	Section string `json:"section"`
}

type fusionCenter struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Role       string `json:"role"`
	Network    string `json:"network"`
	VIP        string `json:"vip"`
	RTOMinutes int    `json:"rtoMinutes"`
	RPOMinutes int    `json:"rpoMinutes"`
	DocRef     string `json:"docRef"`
	Note       string `json:"note"`
}

type fusionLayer struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	DocRef string `json:"docRef"`
	Target string `json:"target"`
	Signal string `json:"signal"`
}

type fusionSite struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Kind      string   `json:"kind"`
	Region    string   `json:"region"`
	Network   string   `json:"network"`
	Mode      string   `json:"mode"`
	NodeMatch []string `json:"nodeMatch"`
	DocRef    string   `json:"docRef"`
	Note      string   `json:"note"`
}

type fusionMetricQuery struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Expr  string `json:"expr"`
	Unit  string `json:"unit"`
}

type fusionDataService struct {
	Name      string              `json:"name"`
	Namespace string              `json:"namespace"`
	Kind      string              `json:"kind"` // statefulset / external
	Type      string              `json:"type"`
	Mode      string              `json:"mode"`
	Primary   string              `json:"primary"`
	Standby   string              `json:"standby"`
	DocRef    string              `json:"docRef"`
	Metrics   []fusionMetricQuery `json:"metrics"`
}

type fusionTenantMeta struct {
	Namespace string `json:"namespace"`
	Tenant    string `json:"tenant"`
	Env       string `json:"env"`
	Mode      string `json:"mode"`
	DocRef    string `json:"docRef"`
}

type fusionConfig struct {
	Version      string              `json:"version"`
	Sources      []fusionDocRef      `json:"sources"`
	Centers      []fusionCenter      `json:"centers"`
	Layers       []fusionLayer       `json:"layers"`
	Sites        []fusionSite        `json:"sites"`
	DataServices []fusionDataService `json:"dataServices"`
	Tenants      []fusionTenantMeta  `json:"tenants"`
}

var (
	fusionCfgOnce sync.Once
	fusionCfgVal  fusionConfig
	fusionCfgPath string
)

// defaultFusionConfig 配置文件缺失时的最小兜底，保证页面不白屏；
// 现场值始终以 config/fusion-config.json 为准。
func defaultFusionConfig() fusionConfig {
	return fusionConfig{
		Version: "fallback",
		Sources: []fusionDocRef{
			{Doc: "安迪苏云原生平台交流 V1.5", Section: "P7/P9/P11-P18/P21-P23/P28-P31"},
			{Doc: "边缘计算方案", Section: "云边协同/边缘自治/批量下发"},
			{Doc: "全栈容灾方案", Section: "六层容灾/中间件主备/Service Mesh"},
		},
		Layers: []fusionLayer{
			{Key: "platform", Name: "平台层", Target: "管理集群容灾 + 业务集群双活", Signal: "nodes"},
			{Key: "data", Name: "数据层", Target: "MySQL/Redis 主备，RTO/RPO 分钟级", Signal: "statefulsets"},
			{Key: "app", Name: "应用层", Target: "应用多副本 + 跨集群调度", Signal: "deployments"},
			{Key: "service", Name: "服务层", Target: "Service Mesh 跨集群服务发现", Signal: "services"},
			{Key: "release", Name: "发布层", Target: "镜像仓库主备 + 发布流水线", Signal: "harbor"},
			{Key: "network", Name: "网络层", Target: "GSLB/智能 DNS + 跨中心互联", Signal: "networkpolicies"},
		},
	}
}

func fusionConfigFilePath() string {
	exe, _ := os.Executable()
	base := filepath.Dir(exe)
	for _, p := range []string{
		filepath.Join(base, "config", "fusion-config.json"),
		filepath.Join(base, "fusion-config.json"),
		"config/fusion-config.json",
		"/opt/k8s-manager/config/fusion-config.json",
		"/opt/k8s-manager/current/fusion-config.json",
	} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return filepath.Join(base, "config", "fusion-config.json")
}

func loadFusionConfig() fusionConfig {
	fusionCfgOnce.Do(func() {
		fusionCfgPath = fusionConfigFilePath()
		data, err := os.ReadFile(fusionCfgPath)
		if err != nil {
			fusionCfgVal = defaultFusionConfig()
			return
		}
		var cfg fusionConfig
		if err := json.Unmarshal(data, &cfg); err != nil {
			fmt.Printf("融合配置解析失败(%s): %v\n", fusionCfgPath, err)
			fusionCfgVal = defaultFusionConfig()
			return
		}
		fusionCfgVal = cfg
	})
	return fusionCfgVal
}

// ---------- 融合活动留痕（独立于平台审计，便于按功能检索） ----------

type fusionActivity struct {
	Time     string `json:"time"`
	Username string `json:"username"`
	Role     string `json:"role"`
	Action   string `json:"action"`
	Target   string `json:"target"`
	Detail   string `json:"detail"`
	ID       string `json:"id"`
}

var fusionActivityMu sync.Mutex

func fusionActivityPath() string {
	if p := os.Getenv("K8M_FUSION_LOG"); p != "" {
		return p
	}
	p := "/opt/k8s-manager/fusion-activities.jsonl"
	if _, err := os.Stat(filepath.Dir(p)); err != nil {
		return filepath.Join(os.TempDir(), "k8s-manager-fusion-activities.jsonl")
	}
	return p
}

func recordFusionActivity(c *gin.Context, action, target, detail, id string) string {
	entry := fusionActivity{
		Time:     time.Now().Format(time.RFC3339),
		Username: c.GetString("username"),
		Role:     c.GetString("role"),
		Action:   action,
		Target:   target,
		Detail:   detail,
		ID:       id,
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return ""
	}
	path := fusionActivityPath()
	fusionActivityMu.Lock()
	defer fusionActivityMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		fmt.Printf("融合留痕目录创建失败: %v\n", err)
		return ""
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		fmt.Printf("融合留痕文件打开失败: %v\n", err)
		return ""
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		fmt.Printf("融合留痕写入失败: %v\n", err)
		return ""
	}
	return path
}

func readFusionActivities(limit int) []fusionActivity {
	items := make([]fusionActivity, 0)
	f, err := os.Open(fusionActivityPath())
	if err != nil {
		return items
	}
	defer f.Close()
	var dec = json.NewDecoder(f)
	for dec.More() {
		var e fusionActivity
		if err := dec.Decode(&e); err != nil {
			break
		}
		items = append(items, e)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Time > items[j].Time })
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items
}

// GET /api/fusion/activities
func fusionActivitiesHandler(c *gin.Context) {
	if !requireAdminOrOperator(c) {
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"file":  fusionActivityPath(),
		"audit": auditFilePath(),
		"items": readFusionActivities(300),
		"total": len(readFusionActivities(0)),
	})
}

// ---------- 集群实测快照 ----------

type fusionNode struct {
	Name       string `json:"name"`
	InternalIP string `json:"internalIP"`
	Role       string `json:"role"`
	Arch       string `json:"arch"`
	Status     string `json:"status"`
	Zone       string `json:"zone"`
	Pods       int    `json:"pods"`
}

type fusionSnapshot struct {
	Nodes           []fusionNode `json:"nodes"`
	Namespaces      []string     `json:"namespaces"`
	ReadyNodes      int          `json:"readyNodes"`
	NotReadyNodes   int          `json:"notReadyNodes"`
	Deployments     int          `json:"deployments"`
	StatefulSets    int          `json:"statefulsets"`
	DaemonSets      int          `json:"daemonsets"`
	Pods            int          `json:"pods"`
	RunningPods     int          `json:"runningPods"`
	Services        int          `json:"services"`
	Ingresses       int          `json:"ingresses"`
	NetworkPolicies int          `json:"networkpolicies"`
	PVs             int          `json:"pvs"`
	PVCs            int          `json:"pvcs"`
	StorageClasses  int          `json:"storageclasses"`
	ResourceQuotas  int          `json:"resourcequotas"`
	CRDs            int          `json:"crds"`
	CNI             string       `json:"cni"`
	Errors          []string     `json:"errors"`
}

func fusionNodeReady(n corev1.Node) bool {
	for _, cond := range n.Status.Conditions {
		if cond.Type == corev1.NodeReady {
			return cond.Status == corev1.ConditionTrue
		}
	}
	return false
}

func fusionNodeInternalIP(n corev1.Node) string {
	for _, a := range n.Status.Addresses {
		if a.Type == corev1.NodeInternalIP {
			return a.Address
		}
	}
	return ""
}

func fusionNodeRole(n corev1.Node) string {
	if _, ok := n.Labels["node-role.kubernetes.io/control-plane"]; ok {
		return "control-plane"
	}
	if _, ok := n.Labels["node-role.kubernetes.io/master"]; ok {
		return "control-plane"
	}
	return "worker"
}

// collectFusionSnapshot 一次性拉取所有需要的基础资源，接口层只做组装，避免重复请求 K8s。
func collectFusionSnapshot() fusionSnapshot {
	s := fusionSnapshot{Nodes: []fusionNode{}, Namespaces: []string{}, Errors: []string{}, CNI: "未识别"}
	cl, err := getClients()
	if err != nil {
		s.Errors = append(s.Errors, "K8s 客户端: "+err.Error())
		return s
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	nodeList, err := cl.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		s.Errors = append(s.Errors, "Nodes: "+err.Error())
	} else {
		for _, n := range nodeList.Items {
			zone := "本地机房"
			if strings.Contains(n.Name, "cloud") {
				zone = "云边站点"
			}
			status := "NotReady"
			if fusionNodeReady(n) {
				status = "Ready"
				s.ReadyNodes++
			} else {
				s.NotReadyNodes++
			}
			s.Nodes = append(s.Nodes, fusionNode{
				Name: n.Name, InternalIP: fusionNodeInternalIP(n), Role: fusionNodeRole(n),
				Arch: n.Labels["kubernetes.io/arch"], Status: status, Zone: zone,
			})
		}
	}

	podList, err := cl.Clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		s.Errors = append(s.Errors, "Pods: "+err.Error())
	} else {
		s.Pods = len(podList.Items)
		podsByNode := map[string]int{}
		for _, p := range podList.Items {
			if p.Status.Phase == corev1.PodRunning {
				s.RunningPods++
			}
			if p.Spec.NodeName != "" {
				podsByNode[p.Spec.NodeName]++
			}
		}
		for i := range s.Nodes {
			s.Nodes[i].Pods = podsByNode[s.Nodes[i].Name]
		}
	}

	nsList, err := cl.Clientset.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		s.Errors = append(s.Errors, "Namespaces: "+err.Error())
	} else {
		for _, ns := range nsList.Items {
			s.Namespaces = append(s.Namespaces, ns.Name)
		}
	}

	if l, e := cl.Clientset.AppsV1().Deployments("").List(ctx, metav1.ListOptions{}); e == nil {
		s.Deployments = len(l.Items)
	} else {
		s.Errors = append(s.Errors, "Deployments: "+e.Error())
	}
	if l, e := cl.Clientset.AppsV1().StatefulSets("").List(ctx, metav1.ListOptions{}); e == nil {
		s.StatefulSets = len(l.Items)
	} else {
		s.Errors = append(s.Errors, "StatefulSets: "+e.Error())
	}
	if l, e := cl.Clientset.AppsV1().DaemonSets("kube-system").List(ctx, metav1.ListOptions{}); e == nil {
		s.DaemonSets = len(l.Items)
		for _, ds := range l.Items {
			n := strings.ToLower(ds.Name)
			if strings.Contains(n, "calico") {
				s.CNI = "Calico"
			}
			if strings.Contains(n, "flannel") {
				s.CNI = "Flannel"
			}
			if strings.Contains(n, "cilium") {
				s.CNI = "Cilium"
			}
		}
	} else {
		s.Errors = append(s.Errors, "DaemonSets: "+e.Error())
	}
	if l, e := cl.Clientset.CoreV1().Services("").List(ctx, metav1.ListOptions{}); e == nil {
		s.Services = len(l.Items)
	} else {
		s.Errors = append(s.Errors, "Services: "+e.Error())
	}
	if l, e := cl.Clientset.NetworkingV1().Ingresses("").List(ctx, metav1.ListOptions{}); e == nil {
		s.Ingresses = len(l.Items)
	} else {
		s.Errors = append(s.Errors, "Ingresses: "+e.Error())
	}
	if l, e := cl.Clientset.NetworkingV1().NetworkPolicies("").List(ctx, metav1.ListOptions{}); e == nil {
		s.NetworkPolicies = len(l.Items)
	} else {
		s.Errors = append(s.Errors, "NetworkPolicies: "+e.Error())
	}
	if l, e := cl.Clientset.CoreV1().PersistentVolumes().List(ctx, metav1.ListOptions{}); e == nil {
		s.PVs = len(l.Items)
	} else {
		s.Errors = append(s.Errors, "PV: "+e.Error())
	}
	if l, e := cl.Clientset.CoreV1().PersistentVolumeClaims("").List(ctx, metav1.ListOptions{}); e == nil {
		s.PVCs = len(l.Items)
	} else {
		s.Errors = append(s.Errors, "PVC: "+e.Error())
	}
	if l, e := cl.Clientset.StorageV1().StorageClasses().List(ctx, metav1.ListOptions{}); e == nil {
		s.StorageClasses = len(l.Items)
	} else {
		s.Errors = append(s.Errors, "StorageClass: "+e.Error())
	}
	if l, e := cl.Clientset.CoreV1().ResourceQuotas("").List(ctx, metav1.ListOptions{}); e == nil {
		s.ResourceQuotas = len(l.Items)
	} else {
		s.Errors = append(s.Errors, "ResourceQuota: "+e.Error())
	}
	if l, e := cl.Discovery.ServerResourcesForGroupVersion("apiextensions.k8s.io/v1"); e == nil && l != nil {
		s.CRDs = len(l.APIResources)
	}
	return s
}

// ---------- 辅助汇总（带缓存，避免频繁打远端） ----------

var (
	fusionBackupMu   sync.Mutex
	fusionBackupAt   time.Time
	fusionBackupList []backupFile
)

func fusionBackups() []backupFile {
	fusionBackupMu.Lock()
	defer fusionBackupMu.Unlock()
	if time.Since(fusionBackupAt) < 60*time.Second && fusionBackupList != nil {
		return fusionBackupList
	}
	fusionBackupList = listBackupFiles()
	fusionBackupAt = time.Now()
	return fusionBackupList
}

type fusionEtcdSummary struct {
	Members   int     `json:"members"`
	Reachable int     `json:"reachable"`
	Keys      int64   `json:"keys"`
	MaxUsed   float64 `json:"maxUsedPercent"`
	Leader    string  `json:"leader"`
}

func fusionEtcd() fusionEtcdSummary {
	out := fusionEtcdSummary{}
	for _, ep := range etcdEndpoints {
		out.Members++
		text, err := httpGetBody(strings.TrimRight(ep, "/") + "/metrics")
		if err != nil {
			continue
		}
		out.Reachable++
		if v, ok := etcdMetricLine(text, "etcd_debugging_mvcc_keys_total"); ok {
			out.Keys += int64(v)
		}
		if v, ok := etcdMetricLine(text, "etcd_mvcc_db_total_size_in_bytes"); ok {
			if q, ok2 := etcdMetricLine(text, "etcd_server_quota_backend_bytes"); ok2 && q > 0 {
				p := v / q * 100
				if p > out.MaxUsed {
					out.MaxUsed = p
				}
			}
		}
		if v, ok := etcdMetricLine(text, "etcd_server_is_leader"); ok && v > 0 {
			out.Leader = strings.TrimPrefix(strings.TrimPrefix(ep, "http://"), "https://")
		}
	}
	return out
}

func fusionHarborHealthy() (bool, string) {
	var parsed struct {
		Status string `json:"status"`
	}
	if err := harborGetJSON("/api/v2.0/health", 5*time.Second, &parsed); err != nil {
		return false, err.Error()
	}
	return parsed.Status == "healthy", parsed.Status
}

func statusLevel(ok bool, partial bool) string {
	if ok {
		return "ready"
	}
	if partial {
		return "partial"
	}
	return "absent"
}

// GET /api/fusion/overview —— 云原生能力全景（PPT 产品族 / 技术架构）
func fusionOverviewHandler(c *gin.Context) {
	cfg := loadFusionConfig()
	s := collectFusionSnapshot()
	backups := fusionBackups()
	etcd := fusionEtcd()
	harborOK, harborStatus := fusionHarborHealthy()

	type capability struct {
		Key     string                   `json:"key"`
		Name    string                   `json:"name"`
		Status  string                   `json:"status"`
		DocRef  string                   `json:"docRef"`
		Detail  string                   `json:"detail"`
		Metrics []map[string]interface{} `json:"metrics"`
		Hint    string                   `json:"hint"`
	}
	caps := []capability{
		{
			Key: "tenant", Name: "多租户与 RBAC", DocRef: "PPT P9/P11",
			Status: statusLevel(s.ResourceQuotas > 0 && len(s.Namespaces) > 0, len(s.Namespaces) > 0),
			Detail: "命名空间隔离 + 角色权限 + 资源配额",
			Metrics: []map[string]interface{}{
				{"label": "命名空间", "value": len(s.Namespaces), "kind": "measured"},
				{"label": "平台用户", "value": userCount(), "kind": "measured"},
				{"label": "ResourceQuota", "value": s.ResourceQuotas, "kind": "measured"},
			},
			Hint: "配额为 0 时表示当前未启用 ResourceQuota，属于「部分具备」",
		},
		{
			Key: "network", Name: "网络与服务暴露", DocRef: "PPT P12/P18/P31",
			Status: statusLevel(s.Services > 0 && s.CNI != "未识别" && s.NetworkPolicies > 0, s.Services > 0),
			Detail: fmt.Sprintf("CNI=%s；Service/Ingress/NetworkPolicy 统一视图", s.CNI),
			Metrics: []map[string]interface{}{
				{"label": "Service", "value": s.Services, "kind": "measured"},
				{"label": "Ingress", "value": s.Ingresses, "kind": "measured"},
				{"label": "NetworkPolicy", "value": s.NetworkPolicies, "kind": "measured"},
			},
			Hint: "CNI 能力矩阵与 MetalLB/GSLB 为文档规划，当前集群未部署时列 0",
		},
		{
			Key: "storage", Name: "存储生命周期", DocRef: "PPT P13/P30",
			Status: statusLevel(s.PVs > 0 && s.PVCs > 0 && s.StorageClasses > 0, s.PVCs > 0),
			Detail: "PV/PVC/StorageClass 多级分配，快照能力需现场 CRD 支持",
			Metrics: []map[string]interface{}{
				{"label": "PV", "value": s.PVs, "kind": "measured"},
				{"label": "PVC", "value": s.PVCs, "kind": "measured"},
				{"label": "StorageClass", "value": s.StorageClasses, "kind": "measured"},
			},
		},
		{
			Key: "security", Name: "安全与合规", DocRef: "PPT P14",
			Status: statusLevel(s.NetworkPolicies > 0 && len(readFusionActivities(0)) >= 0, s.NetworkPolicies > 0),
			Detail: "RBAC + 网络隔离 + 证书 + 审计留痕（页面可跳转审计日志）",
			Metrics: []map[string]interface{}{
				{"label": "网络策略", "value": s.NetworkPolicies, "kind": "measured"},
				{"label": "融合留痕", "value": len(readFusionActivities(0)), "kind": "measured"},
			},
			Hint: "镜像漏洞/CIS 合规为文档规划项，未接入扫描器时不显示数字",
		},
		{
			Key: "data", Name: "数据服务与中间件", DocRef: "PPT P17-P19/P28",
			Status: statusLevel(s.StatefulSets > 0, false),
			Detail: "有状态应用清单 + 主备指标，详见「数据服务」页面",
			Metrics: []map[string]interface{}{
				{"label": "StatefulSet", "value": s.StatefulSets, "kind": "measured"},
				{"label": "CRD", "value": s.CRDs, "kind": "measured"},
			},
		},
		{
			Key: "edge", Name: "云边协同纳管", DocRef: "边缘计算方案 P11-P16",
			Status: statusLevel(hasCloudReady(s.Nodes), len(s.Nodes) > 0),
			Detail: "云节点经 WireGuard 纳管，站点规划见「边缘站点」页面",
			Metrics: []map[string]interface{}{
				{"label": "Ready 节点", "value": s.ReadyNodes, "kind": "measured"},
				{"label": "未就绪节点", "value": s.NotReadyNodes, "kind": "measured"},
			},
			Hint: "node02 为用户主动关机，按约定不纳入告警处置",
		},
		{
			Key: "dr", Name: "六层业务连续性", DocRef: "PPT P21-P23 / 全栈容灾 P3",
			Status: statusLevel(len(backups) > 0 && etcd.Reachable > 0 && harborOK, len(backups) > 0 || etcd.Reachable > 0),
			Detail: fmt.Sprintf("备份 %d 份；etcd %d/%d 可达；Harbor=%s", len(backups), etcd.Reachable, etcd.Members, harborStatus),
			Metrics: []map[string]interface{}{
				{"label": "备份份数", "value": len(backups), "kind": "measured"},
				{"label": "etcd 可用率", "value": fmt.Sprintf("%d/%d", etcd.Reachable, etcd.Members), "kind": "measured"},
			},
		},
		{
			Key: "market", Name: "组件市场", DocRef: "PPT P16",
			Status: statusLevel(s.CRDs > 0, false),
			Detail: "产品级/精选级/社区级组件目录为规划项；CRD 数量反映可纳管 Operator 基础",
			Metrics: []map[string]interface{}{
				{"label": "CRD", "value": s.CRDs, "kind": "measured"},
				{"label": "Helm/Operator", "value": "文档规划", "kind": "planned"},
			},
		},
	}
	c.JSON(http.StatusOK, gin.H{
		"generatedAt":   time.Now().Format(time.RFC3339),
		"configPath":    fusionCfgPath,
		"configVersion": cfg.Version,
		"sources":       cfg.Sources,
		"summary": gin.H{
			"nodes": s.ReadyNodes, "nodesTotal": len(s.Nodes), "pods": s.Pods,
			"namespaces": len(s.Namespaces), "cni": s.CNI, "crds": s.CRDs,
		},
		"capabilities": caps,
		"errors":       s.Errors,
	})
}

func hasCloudReady(nodes []fusionNode) bool {
	for _, n := range nodes {
		if strings.Contains(n.Name, "cloud") && n.Status == "Ready" {
			return true
		}
	}
	return false
}

// GET /api/fusion/dr —— 六层容灾态势（业务连续性与全栈容灾）
func fusionDRHandler(c *gin.Context) {
	cfg := loadFusionConfig()
	s := collectFusionSnapshot()
	backups := fusionBackups()
	etcd := fusionEtcd()
	harborOK, harborStatus := fusionHarborHealthy()

	signalValue := func(key string) interface{} {
		switch key {
		case "nodes":
			return fmt.Sprintf("%d/%d Ready", s.ReadyNodes, len(s.Nodes))
		case "statefulsets":
			return s.StatefulSets
		case "deployments":
			return s.Deployments
		case "services":
			return s.Services
		case "harbor":
			if harborOK {
				return "healthy"
			}
			return harborStatus
		case "networkpolicies":
			return s.NetworkPolicies
		case "etcd":
			return fmt.Sprintf("%d/%d reachable", etcd.Reachable, etcd.Members)
		case "backups":
			return len(backups)
		}
		return "-"
	}

	type layerView struct {
		fusionLayer
		Measured interface{} `json:"measured"`
		Kind     string      `json:"kind"`
	}
	layers := make([]layerView, 0, len(cfg.Layers))
	for _, l := range cfg.Layers {
		layers = append(layers, layerView{fusionLayer: l, Measured: signalValue(l.Signal), Kind: "measured"})
	}

	backupItems := make([]gin.H, 0)
	for i, b := range backups {
		if i >= 12 {
			break
		}
		backupItems = append(backupItems, gin.H{
			"file": b.File, "dir": b.Dir, "size": b.Size, "time": b.Time, "path": backupFilePath(b),
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"generatedAt":  time.Now().Format(time.RFC3339),
		"configPath":   fusionCfgPath,
		"centers":      cfg.Centers,
		"layers":       layers,
		"etcd":         etcd,
		"harbor":       gin.H{"healthy": harborOK, "status": harborStatus, "url": harborBase()},
		"backups":      backupItems,
		"backupTotal":  len(backups),
		"activities":   readFusionActivities(15),
		"activityFile": fusionActivityPath(),
		"notes": []string{
			"RTO/RPO 与 VIP/域名为文档规划值，需现场切换演练后确认",
			"当前为单管理集群 + 云边节点，未部署异地备管理集群；容灾等级按「规划中」呈现",
			"node02 为用户主动关机，相关告警已按约定静默，不在本页作为故障计数",
		},
		"errors": s.Errors,
	})
}

// POST /api/fusion/dr/drill —— 容灾演练登记（只登记计划与结果，不执行真实切换）
type fusionDrillReq struct {
	Title  string `json:"title" binding:"required"`
	Scope  string `json:"scope"`
	Result string `json:"result"`
}

func fusionDrillCreate(c *gin.Context) {
	if !requireAdminOrOperator(c) {
		return
	}
	var req fusionDrillReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "演练标题不能为空"})
		return
	}
	req.Title = strings.TrimSpace(req.Title)
	if len(req.Title) > 120 {
		req.Title = req.Title[:120]
	}
	if req.Scope == "" {
		req.Scope = "六层容灾"
	}
	if req.Result == "" {
		req.Result = "计划登记，未执行真实切换"
	}
	id := fmt.Sprintf("DRILL-%s", time.Now().Format("20060102-150405"))
	detail := fmt.Sprintf("范围=%s；结果=%s", req.Scope, req.Result)
	path := recordFusionActivity(c, "容灾演练登记", req.Title, detail, id)
	recordAudit(c, "容灾演练登记", req.Title, detail)
	c.JSON(http.StatusOK, gin.H{
		"id": id, "title": req.Title, "scope": req.Scope, "result": req.Result,
		"activityFile": path, "auditFile": auditFilePath(),
		"warning": "本接口仅登记演练记录，不会执行任何主备切换或数据变更",
	})
}

// GET /api/fusion/edge —— 边缘站点与云边协同
func fusionEdgeHandler(c *gin.Context) {
	cfg := loadFusionConfig()
	s := collectFusionSnapshot()

	type siteView struct {
		fusionSite
		LiveNodes []fusionNode `json:"liveNodes"`
		Ready     int          `json:"ready"`
		Total     int          `json:"total"`
	}
	sites := make([]siteView, 0, len(cfg.Sites))
	for _, site := range cfg.Sites {
		v := siteView{fusionSite: site, LiveNodes: []fusionNode{}}
		for _, n := range s.Nodes {
			for _, m := range site.NodeMatch {
				if n.Name == m || (m == "*" && n.Zone == "本地机房") {
					v.LiveNodes = append(v.LiveNodes, n)
					v.Total++
					if n.Status == "Ready" {
						v.Ready++
					}
					break
				}
			}
		}
		sites = append(sites, v)
	}

	c.JSON(http.StatusOK, gin.H{
		"generatedAt":  time.Now().Format(time.RFC3339),
		"configPath":   fusionCfgPath,
		"sites":        sites,
		"nodes":        s.Nodes,
		"batchPlans":   fusionBatchPlans(20),
		"activityFile": fusionActivityPath(),
		"capabilities": []gin.H{
			{"name": "站点自动注册/断线重连", "source": "文档规划", "status": "planned"},
			{"name": "Chart 包批量下发", "source": "文档规划；当前提供下发计划生成与留痕", "status": "partial"},
			{"name": "边缘自治（断网业务不中断）", "source": "文档规划", "status": "planned"},
			{"name": "镜像按租户推送", "source": "文档规划；Harbor 实测可用", "status": "partial"},
		},
		"errors": s.Errors,
	})
}

func fusionBatchPlans(limit int) []fusionActivity {
	out := make([]fusionActivity, 0)
	for _, a := range readFusionActivities(0) {
		if a.Action == "边缘应用下发计划" {
			out = append(out, a)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out
}

// POST /api/fusion/edge/batch —— 生成边缘应用批量下发计划（不执行 kubectl）
type fusionBatchReq struct {
	SiteID    string `json:"siteId" binding:"required"`
	Chart     string `json:"chart" binding:"required"`
	Namespace string `json:"namespace"`
	ImageTag  string `json:"imageTag"`
	Replicas  int    `json:"replicas"`
	Note      string `json:"note"`
}

func fusionBatchCreate(c *gin.Context) {
	if !requireAdminOrOperator(c) {
		return
	}
	var req fusionBatchReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "站点与 Chart 不能为空"})
		return
	}
	cfg := loadFusionConfig()
	siteName := req.SiteID
	found := false
	for _, site := range cfg.Sites {
		if site.ID == req.SiteID {
			siteName = site.Name
			found = true
			break
		}
	}
	if !found {
		c.JSON(http.StatusBadRequest, gin.H{"error": "站点 ID 不存在，请先刷新页面"})
		return
	}
	if req.Namespace == "" {
		req.Namespace = "default"
	}
	if req.Replicas < 0 || req.Replicas > 100 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "副本数需在 0-100 之间"})
		return
	}
	id := fmt.Sprintf("BATCH-%s", time.Now().Format("20060102-150405"))
	commands := []string{
		fmt.Sprintf("# 站点：%s（下发计划 %s）", siteName, id),
		fmt.Sprintf("kubectl create namespace %s --dry-run=client -o yaml | kubectl apply -f -", req.Namespace),
		fmt.Sprintf("kubectl -n %s create deployment %s --image=%s --dry-run=client -o yaml | kubectl apply -f -", req.Namespace, req.Chart, req.ImageTag),
		fmt.Sprintf("kubectl -n %s scale deployment/%s --replicas=%d", req.Namespace, req.Chart, req.Replicas),
	}
	detail := fmt.Sprintf("站点=%s；Chart=%s；镜像=%s；副本=%d；备注=%s", siteName, req.Chart, req.ImageTag, req.Replicas, req.Note)
	path := recordFusionActivity(c, "边缘应用下发计划", id, detail, id)
	recordAudit(c, "边缘应用下发计划", id, detail)
	c.JSON(http.StatusOK, gin.H{
		"id": id, "site": siteName, "commands": commands,
		"activityFile": path, "auditFile": auditFilePath(),
		"warning": "仅生成下发计划与命令清单，未执行任何集群变更；执行前请人工复核",
	})
}

// GET /api/fusion/dataservices —— 数据服务与中间件主备态势
func fusionDataServicesHandler(c *gin.Context) {
	cfg := loadFusionConfig()
	cl, err := getClients()
	stsMap := map[string]int{}
	deployMap := map[string]int{}
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if list, e := cl.Clientset.AppsV1().StatefulSets("").List(ctx, metav1.ListOptions{}); e == nil {
			for _, st := range list.Items {
				stsMap[st.Namespace+"/"+st.Name] = int(st.Status.ReadyReplicas)
			}
		}
		if list, e := cl.Clientset.AppsV1().Deployments("").List(ctx, metav1.ListOptions{}); e == nil {
			for _, d := range list.Items {
				deployMap[d.Namespace+"/"+d.Name] = int(d.Status.ReadyReplicas)
			}
		}
	}

	type serviceView struct {
		fusionDataService
		ReadyReplicas interface{} `json:"readyReplicas"`
		Detected      bool        `json:"detected"`
		Metrics       []gin.H     `json:"metricValues"`
	}
	views := make([]serviceView, 0, len(cfg.DataServices))
	for _, svc := range cfg.DataServices {
		v := serviceView{fusionDataService: svc, ReadyReplicas: "未纳入 K8s 工作负载", Detected: false, Metrics: []gin.H{}}
		if svc.Kind == "statefulset" {
			if n, ok := stsMap[svc.Namespace+"/"+svc.Name]; ok {
				v.ReadyReplicas = n
				v.Detected = true
			}
		} else if svc.Kind == "deployment" {
			if n, ok := deployMap[svc.Namespace+"/"+svc.Name]; ok {
				v.ReadyReplicas = n
				v.Detected = true
			}
		}
		for _, m := range svc.Metrics {
			item := gin.H{"key": m.Key, "label": m.Label, "unit": m.Unit, "kind": "measured", "value": nil}
			if vals, e := promQuery(m.Expr); e == nil {
				for _, val := range vals {
					item["value"] = val
					break
				}
			} else {
				item["error"] = e.Error()
			}
			v.Metrics = append(v.Metrics, item)
		}
		views = append(views, v)
	}

	c.JSON(http.StatusOK, gin.H{
		"generatedAt": time.Now().Format(time.RFC3339),
		"configPath":  fusionCfgPath,
		"services":    views,
		"notes": []string{
			"实例清单与 RTO/RPO 等级来自文档规划配置，需按现场实际情况修改 config/fusion-config.json",
			"StatefulSet 就绪副本来自 K8s API；主从同步指标来自 Prometheus，查询不到时显示「未采集」",
			"MGR 无原生监控指标、MinIO 主备为 Alpha 能力（文档原注），本页不对其做健康承诺",
		},
	})
}

// GET /api/fusion/tenants —— 租户工作空间与配额
func fusionTenantsHandler(c *gin.Context) {
	cfg := loadFusionConfig()
	s := collectFusionSnapshot()

	type tenantView struct {
		Namespace  string `json:"namespace"`
		Tenant     string `json:"tenant"`
		Env        string `json:"env"`
		Mode       string `json:"mode"`
		DocRef     string `json:"docRef"`
		Registered bool   `json:"registered"`
		Period     string `json:"period"`
	}
	meta := map[string]fusionTenantMeta{}
	for _, m := range cfg.Tenants {
		meta[m.Namespace] = m
	}
	views := make([]tenantView, 0, len(s.Namespaces))
	for _, ns := range s.Namespaces {
		v := tenantView{Namespace: ns, Tenant: "未登记租户", Env: "待确认", Mode: "文档规划值", DocRef: "PPT P11", Registered: false, Period: "measured"}
		if m, ok := meta[ns]; ok {
			v.Tenant, v.Env, v.Mode, v.DocRef, v.Registered = m.Tenant, m.Env, m.Mode, m.DocRef, true
		}
		views = append(views, v)
	}
	roles := make([]gin.H, 0)
	for _, r := range rolesCatalog {
		roles = append(roles, gin.H{"name": r.Name, "description": r.Description})
	}
	c.JSON(http.StatusOK, gin.H{
		"generatedAt":     time.Now().Format(time.RFC3339),
		"configPath":      fusionCfgPath,
		"tenants":         views,
		"registeredCount": len(cfg.Tenants),
		"users":           userCount(),
		"roles":           roles,
		"resourceQuotas":  s.ResourceQuotas,
		"notes": []string{
			"命名空间为实测；租户归属/环境/专享共享模式为文档规划配置，未登记时显示「待确认」",
			"配额明细可在「安全与治理 → 资源配额 Quota」按命名空间查看",
		},
		"errors": s.Errors,
	})
}
