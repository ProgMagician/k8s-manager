package main

// topology.go —— 服务拓扑与关联分析模块
// 功能：
//  1. 梳理命名空间（或全集群）内 工作负载 / Pod / Service / Ingress / 节点 / 配置 / 存储 / 证书 / StorageClass 的关联关系
//  2. 为每个对象给出中文「用途说明」（内置知识库，按名称与标签推断）与「健康状态」（绿/黄/红/灰）
//  3. 删除预览：删除某资源前，列出会被级联删除、可选删除（共享配置/存储）的资源
//  4. 级联删除：按预览结果批量删除，系统命名空间受保护
//
// 拓扑连线方向统一自左向右：
//
//	Ingress → Service → Deployment/StatefulSet/DaemonSet → Pod → Node
//	Pod → ConfigMap / Secret / PVC → StorageClass
//	Ingress → TLS 证书

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ---------------- 数据结构 ----------------

// topoNode 拓扑图中的一个节点（一个 K8s 对象）
type topoNode struct {
	ID         string            `json:"id"`                   // 唯一标识: kind/namespace/name
	Kind       string            `json:"kind"`                 // deployment/statefulset/daemonset/service/ingress/pod/configmap/secret/pvc/cert/node/storageclass
	Ns         string            `json:"namespace"`
	Name       string            `json:"name"`
	Purpose    string            `json:"purpose"`              // 中文用途说明
	Detail     string            `json:"detail,omitempty"`     // 关键信息摘要
	Labels     map[string]string `json:"labels,omitempty"`
	Extra      map[string]string `json:"extra,omitempty"`      // 扩展键值（端口/镜像/宿主等）
	Status     string            `json:"status"`               // healthy/warning/critical/unknown
	StatusText string            `json:"statusText"`           // 中文状态
	Reason     string            `json:"reason,omitempty"`     // 异常原因
	Badges     []string          `json:"badges,omitempty"`     // 关键指标标签
}

// topoEdge 两个节点之间的关联（From → To，Rel 描述关系）
type topoEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
	Rel  string `json:"rel"` // creates/selector/backend/tls/mount/env/storage/schedule/provision
}

// topoResult 完整拓扑返回
type topoResult struct {
	Namespace   string      `json:"namespace"`
	Nodes       []*topoNode `json:"nodes"`
	Edges       []*topoEdge `json:"edges"`
	Summary     map[string]int `json:"summary"`    // 各 kind 数量统计
	Health      map[string]int `json:"health"`     // healthy/warning/critical/unknown 计数
	Problems    []*topoNode   `json:"problems"`   // 异常资源清单（warning + critical）
	GeneratedAt string        `json:"generatedAt"` // 生成时间
}

// ---------------- 用途知识库（按名称/标签关键词推断中文用途） ----------------

var purposeKeywords = []struct {
	Keys    []string
	Purpose string
}{
	{[]string{"music"}, "云音音乐网站：Go 纯标准库音频播放服务（NodePort 30080）"},
	{[]string{"english"}, "英语进阶学堂：词汇/语法/音标学习网站（NodePort 30100）"},
	{[]string{"aiops"}, "AIOps 智能运维引擎：异常检测/告警归并/根因分析/健康评分（NodePort 30090）"},
	{[]string{"prometheus", "prom-"}, "Prometheus 监控：指标采集与时序存储"},
	{[]string{"alertmanager"}, "Alertmanager：告警聚合、分组、静默与路由"},
	{[]string{"dingtalk", "ding-ding"}, "钉钉通知器：把 Prometheus 告警推送到钉钉群"},
	{[]string{"grafana"}, "Grafana：监控可视化面板"},
	{[]string{"node-exporter"}, "节点指标采集器：CPU/内存/磁盘/网络等主机指标"},
	{[]string{"kube-state-metrics"}, "K8s 对象状态指标导出器（Deployment/Pod 状态等）"},
	{[]string{"fluent-bit"}, "日志采集守护进程：收集容器日志发送到 Elasticsearch"},
	{[]string{"elasticsearch", "-es-"}, "Elasticsearch：日志存储与全文检索"},
	{[]string{"kibana"}, "Kibana：日志查询与可视化界面"},
	{[]string{"k8s-manager", "manager-platform"}, "K8s 管理平台（本平台后端，NodePort 18080）"},
	{[]string{"prom-guardian"}, "Prometheus 守护 Operator：配置漂移修复/OOM 自愈/自动扩容"},
	{[]string{"niubwaf"}, "NiuBWAF：Web 应用防火墙（HTTP/HTTPS 反向代理）"},
	{[]string{"calico"}, "Calico：容器网络 CNI 插件（Pod 网络互通与策略）"},
	{[]string{"coredns"}, "CoreDNS：集群内部 DNS 域名解析"},
	{[]string{"kube-proxy"}, "kube-proxy：Service 转发规则维护（iptables/IPVS）"},
	{[]string{"kube-apiserver"}, "kube-apiserver：K8s 集群唯一入口 API"},
	{[]string{"kube-scheduler"}, "kube-scheduler：Pod 调度器"},
	{[]string{"kube-controller"}, "kube-controller-manager：控制器管理器"},
	{[]string{"etcd"}, "etcd：分布式键值存储，保存整个集群的状态数据"},
	{[]string{"traefik"}, "Traefik：Ingress 流量入口控制器"},
	{[]string{"ingress-nginx", "nginx-ingress"}, "Nginx Ingress Controller：七层流量入口"},
	{[]string{"argocd"}, "ArgoCD：GitOps 持续部署工具"},
	{[]string{"local-path-provisioner"}, "local-path 动态存储供应器：自动创建 PV"},
	{[]string{"metrics-server"}, "metrics-server：资源指标聚合（kubectl top 数据来源）"},
	{[]string{"helm"}, "Helm 安装的组件"},
	{[]string{"frontend", "web"}, "Web 前端服务"},
	{[]string{"backend", "api"}, "后端 API 服务"},
}

// 命名空间级别的用途默认说明
var nsPurpose = map[string]string{
	"music":       "音乐网站业务空间",
	"english":     "英语学习网站业务空间",
	"monitoring":  "监控告警栈（kube-prometheus-stack）",
	"aiops":       "AIOps 智能运维引擎",
	"niubwaf":     "NiuBWAF 防火墙",
	"kube-system": "Kubernetes 系统组件（禁止随意删除）",
	"kube-public": "集群公共信息",
	"kube-node-lease": "节点心跳租约",
}

// purposeFor 生成对象用途说明：先查命名空间默认，再按关键词匹配，最后兜底
func purposeFor(kind, ns, name string, labels map[string]string) string {
	// 1. 标签 app / app.kubernetes.io/name / k8s-app 优先（最准确）
	for _, key := range []string{"app.kubernetes.io/name", "app", "k8s-app"} {
		if v, ok := labels[key]; ok && v != "" {
			if p := matchPurposeKeyword(v); p != "" {
				return p
			}
		}
	}
	// 2. 名称关键词
	if p := matchPurposeKeyword(name); p != "" {
		return p
	}
	// 3. 按 kind 兜底
	switch kind {
	case "deployment":
		return "Deployment 工作负载（用途未知，可按名称推断）"
	case "statefulset":
		return "StatefulSet 有状态工作负载（用途未知）"
	case "daemonset":
		return "DaemonSet 节点守护进程（每节点运行一份）"
	case "service":
		return "Service 服务：为 Pod 提供稳定访问地址"
	case "ingress":
		return "Ingress 七层路由入口"
	case "pod":
		return "Pod 容器组"
	case "configmap":
		return "ConfigMap 配置字典"
	case "secret":
		return "Secret 密钥/敏感配置"
	case "cert":
		return "TLS 证书（供 Ingress HTTPS 使用）"
	case "pvc":
		return "PVC 存储声明（持久卷）"
	case "storageclass":
		return "StorageClass 动态存储供应规则"
	case "node":
		return "集群节点（承载 Pod 的物理/虚拟主机）"
	}
	// 4. 命名空间说明
	if p, ok := nsPurpose[ns]; ok {
		return p
	}
	return "用途未知"
}

func matchPurposeKeyword(name string) string {
	lower := strings.ToLower(name)
	for _, kw := range purposeKeywords {
		for _, k := range kw.Keys {
			if strings.Contains(lower, k) {
				return kw.Purpose
			}
		}
	}
	return ""
}

// ---------------- 拓扑发现 ----------------

// topologyHandler GET /api/topology?namespace=xxx（空=全部命名空间）
func topologyHandler(c *gin.Context) {
	cl, err := getClients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	nsFilter := c.Query("namespace")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	res, err := buildTopology(ctx, cl, nsFilter)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

// buildTopology 拉取各资源并构建节点与边
func buildTopology(ctx context.Context, cl *K8sClients, nsFilter string) (*topoResult, error) {
	listNS := func(fn func(string) error) error {
		if nsFilter != "" {
			return fn(nsFilter)
		}
		nsList, err := cl.Clientset.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
		if err != nil {
			return err
		}
		for _, n := range nsList.Items {
			if err := fn(n.Name); err != nil {
				return err
			}
		}
		return nil
	}

	res := &topoResult{
		Namespace: nsFilter,
		Nodes:     []*topoNode{},
		Edges:     []*topoEdge{},
		Summary:   map[string]int{},
		Health:    map[string]int{statusHealthy: 0, statusWarning: 0, statusCritical: 0, statusUnknown: 0},
		Problems:  []*topoNode{},
	}
	addNode := func(n *topoNode) {
		if n.Status == "" {
			n.Status = statusUnknown
		}
		if n.StatusText == "" {
			n.StatusText = n.Status
		}
		res.Nodes = append(res.Nodes, n)
		res.Summary[n.Kind]++
		res.Health[n.Status]++
		if n.Status == statusWarning || n.Status == statusCritical {
			res.Problems = append(res.Problems, n)
		}
	}
	addEdge := func(from, to, rel string) {
		// 防重复边
		for _, e := range res.Edges {
			if e.From == from && e.To == to && e.Rel == rel {
				return
			}
		}
		res.Edges = append(res.Edges, &topoEdge{From: from, To: to, Rel: rel})
	}

	// 索引：pod owner、pod labels、pod 就绪状态、podIP
	podOwner := map[string]string{}    // podID -> workloadID（通过 OwnerReferences 解析）
	podLabels := map[string]map[string]string{}
	podReady := map[string]bool{}      // podID -> 是否就绪且有 IP
	usedNodes := map[string]bool{}     // 承载 Pod 的节点名

	// ---- Pod ----
	var allPods []corev1.Pod
	err := listNS(func(ns string) error {
		pods, err := cl.Clientset.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil // 某命名空间失败不阻塞整体
		}
		allPods = append(allPods, pods.Items...)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("获取 Pod 失败: %w", err)
	}
	for i := range allPods {
		pod := &allPods[i]
		id := "pod/" + pod.Namespace + "/" + pod.Name
		podLabels[id] = pod.Labels
		podReady[id] = pod.Status.PodIP != "" && pod.Status.Phase == corev1.PodRunning && podConditionTrue(pod, corev1.ContainersReady)
		if pod.Spec.NodeName != "" {
			usedNodes[pod.Spec.NodeName] = true
		}

		// 容器镜像摘要
		imgs := []string{}
		for _, ct := range pod.Spec.Containers {
			imgs = append(imgs, ct.Image)
		}
		health, restarts := evalPod(pod)
		detail := fmt.Sprintf("%s @%s | %s", pod.Status.Phase, pod.Spec.NodeName, strings.Join(imgs, ", "))
		if pod.Status.Phase == corev1.PodRunning {
			detail = fmt.Sprintf("Running @%s | IP %s | %s", pod.Spec.NodeName, pod.Status.PodIP, strings.Join(imgs, ", "))
		}
		if restarts > 0 {
			detail += fmt.Sprintf(" | 重启 %d 次", restarts)
		}
		extra := map[string]string{
			"phase": string(pod.Status.Phase), "node": pod.Spec.NodeName, "ip": pod.Status.PodIP,
			"restarts": fmt.Sprint(restarts), "images": strings.Join(imgs, ","),
			"qos": string(pod.Status.QOSClass), "startedAt": podStartTime(pod),
		}
		addNode(&topoNode{
			ID: id, Kind: "pod", Ns: pod.Namespace, Name: pod.Name,
			Purpose: purposeFor("pod", pod.Namespace, pod.Name, pod.Labels),
			Detail:  detail, Labels: pod.Labels, Extra: extra,
			Status: health.Status, StatusText: health.Text, Reason: health.Reason, Badges: health.Badges,
		})
		// OwnerReferences 解析：pod → rs/sts/ds
		for _, or := range pod.OwnerReferences {
			switch or.Kind {
			case "ReplicaSet":
				podOwner[id] = "replicaset/" + pod.Namespace + "/" + or.Name
			case "StatefulSet":
				podOwner[id] = "statefulset/" + pod.Namespace + "/" + or.Name
				addEdge("statefulset/"+pod.Namespace+"/"+or.Name, id, "creates")
			case "DaemonSet":
				podOwner[id] = "daemonset/" + pod.Namespace + "/" + or.Name
				addEdge("daemonset/"+pod.Namespace+"/"+or.Name, id, "creates")
			case "Job", "CronJob", "Node":
				podOwner[id] = strings.ToLower(or.Kind) + "/" + pod.Namespace + "/" + or.Name
			}
		}
		// Pod 所在节点
		if pod.Spec.NodeName != "" {
			addEdge(id, "node/"+pod.Spec.NodeName, "schedule")
		}
		// Pod 挂载的卷（cm/secret/pvc）
		for _, v := range pod.Spec.Volumes {
			switch {
			case v.ConfigMap != nil:
				addEdge(id, "configmap/"+pod.Namespace+"/"+v.ConfigMap.Name, "mount")
			case v.Secret != nil:
				addEdge(id, "secret/"+pod.Namespace+"/"+v.Secret.SecretName, "mount")
			case v.PersistentVolumeClaim != nil:
				addEdge(id, "pvc/"+pod.Namespace+"/"+v.PersistentVolumeClaim.ClaimName, "storage")
			}
		}
		// 环境变量引用
		for _, ct := range pod.Spec.Containers {
			for _, ef := range ct.EnvFrom {
				if ef.ConfigMapRef != nil {
					addEdge(id, "configmap/"+pod.Namespace+"/"+ef.ConfigMapRef.Name, "env")
				}
				if ef.SecretRef != nil {
					addEdge(id, "secret/"+pod.Namespace+"/"+ef.SecretRef.Name, "env")
				}
			}
			for _, ev := range ct.Env {
				if ev.ValueFrom == nil {
					continue
				}
				if ev.ValueFrom.ConfigMapKeyRef != nil {
					addEdge(id, "configmap/"+pod.Namespace+"/"+ev.ValueFrom.ConfigMapKeyRef.Name, "env")
				}
				if ev.ValueFrom.SecretKeyRef != nil {
					addEdge(id, "secret/"+pod.Namespace+"/"+ev.ValueFrom.SecretKeyRef.Name, "env")
				}
			}
		}
	}

	// ReplicaSet → Deployment（pod owner 链上一级）
	rsOwner := map[string]string{}
	err = listNS(func(ns string) error {
		rss, err := cl.Clientset.AppsV1().ReplicaSets(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil
		}
		for _, rs := range rss.Items {
			for _, or := range rs.OwnerReferences {
				if or.Kind == "Deployment" {
					rsOwner["replicaset/"+rs.Namespace+"/"+rs.Name] = "deployment/" + rs.Namespace + "/" + or.Name
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("获取 ReplicaSet 失败: %w", err)
	}
	for podID, owner := range podOwner {
		if dep, ok := rsOwner[owner]; ok {
			addEdge(dep, podID, "creates")
		}
	}

	// ---- 工作负载（Deployment/StatefulSet/DaemonSet）----
	listNS(func(ns string) error {
		dl, err := cl.Clientset.AppsV1().Deployments(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil
		}
		for i := range dl.Items {
			d := &dl.Items[i]
			id := "deployment/" + d.Namespace + "/" + d.Name
			desired := int32(0)
			if d.Spec.Replicas != nil {
				desired = *d.Spec.Replicas
			}
			health := evalReplicas(desired, d.Status.ReadyReplicas, d.Status.AvailableReplicas, d.Status.UpdatedReplicas)
			img := ""
			if len(d.Spec.Template.Spec.Containers) > 0 {
				img = d.Spec.Template.Spec.Containers[0].Image
			}
			addNode(&topoNode{
				ID: id, Kind: "deployment", Ns: d.Namespace, Name: d.Name,
				Purpose: purposeFor("deployment", d.Namespace, d.Name, d.Labels),
				Detail:  fmt.Sprintf("副本 %d/%d | %s", d.Status.ReadyReplicas, desired, img),
				Labels:  d.Labels,
				Extra: map[string]string{
					"replicas": fmt.Sprint(desired), "ready": fmt.Sprint(d.Status.ReadyReplicas),
					"available": fmt.Sprint(d.Status.AvailableReplicas), "image": img,
					"strategy": string(d.Spec.Strategy.Type),
				},
				Status: health.Status, StatusText: health.Text, Reason: health.Reason, Badges: health.Badges,
			})
		}
		return nil
	})

	listNS(func(ns string) error {
		sl, err := cl.Clientset.AppsV1().StatefulSets(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil
		}
		for i := range sl.Items {
			s := &sl.Items[i]
			id := "statefulset/" + s.Namespace + "/" + s.Name
			desired := int32(0)
			if s.Spec.Replicas != nil {
				desired = *s.Spec.Replicas
			}
			health := evalReplicas(desired, s.Status.ReadyReplicas, s.Status.AvailableReplicas, s.Status.UpdatedReplicas)
			img := ""
			if len(s.Spec.Template.Spec.Containers) > 0 {
				img = s.Spec.Template.Spec.Containers[0].Image
			}
			addNode(&topoNode{
				ID: id, Kind: "statefulset", Ns: s.Namespace, Name: s.Name,
				Purpose: purposeFor("statefulset", s.Namespace, s.Name, s.Labels),
				Detail:  fmt.Sprintf("副本 %d/%d | %s", s.Status.ReadyReplicas, desired, img),
				Labels:  s.Labels,
				Extra: map[string]string{
					"replicas": fmt.Sprint(desired), "ready": fmt.Sprint(s.Status.ReadyReplicas),
					"available": fmt.Sprint(s.Status.AvailableReplicas), "image": img,
				},
				Status: health.Status, StatusText: health.Text, Reason: health.Reason, Badges: health.Badges,
			})
		}
		return nil
	})

	listNS(func(ns string) error {
		dl, err := cl.Clientset.AppsV1().DaemonSets(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil
		}
		for i := range dl.Items {
			d := &dl.Items[i]
			id := "daemonset/" + d.Namespace + "/" + d.Name
			health := evalReplicas(d.Status.DesiredNumberScheduled, d.Status.NumberReady, d.Status.NumberAvailable, d.Status.UpdatedNumberScheduled)
			img := ""
			if len(d.Spec.Template.Spec.Containers) > 0 {
				img = d.Spec.Template.Spec.Containers[0].Image
			}
			addNode(&topoNode{
				ID: id, Kind: "daemonset", Ns: d.Namespace, Name: d.Name,
				Purpose: purposeFor("daemonset", d.Namespace, d.Name, d.Labels),
				Detail:  fmt.Sprintf("期望 %d / 就绪 %d", d.Status.DesiredNumberScheduled, d.Status.NumberReady),
				Labels:  d.Labels,
				Extra: map[string]string{
					"replicas": fmt.Sprint(d.Status.DesiredNumberScheduled), "ready": fmt.Sprint(d.Status.NumberReady),
					"available": fmt.Sprint(d.Status.NumberAvailable), "image": img,
				},
				Status: health.Status, StatusText: health.Text, Reason: health.Reason, Badges: health.Badges,
			})
		}
		return nil
	})

	// ---- Service ----
	err = listNS(func(ns string) error {
		svcs, err := cl.Clientset.CoreV1().Services(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil
		}
		for i := range svcs.Items {
			svc := &svcs.Items[i]
			id := "service/" + svc.Namespace + "/" + svc.Name
			ports := []string{}
			for _, p := range svc.Spec.Ports {
				if p.NodePort > 0 {
					ports = append(ports, fmt.Sprintf("%d:%d/%s", int(p.Port), int(p.NodePort), p.Protocol))
				} else {
					ports = append(ports, fmt.Sprintf("%d/%s", int(p.Port), p.Protocol))
				}
			}
			// 后端端点数：命中 selector 且就绪的 Pod
			endpoints := 0
			if len(svc.Spec.Selector) > 0 {
				for podID, labels := range podLabels {
					if podNsName(podID) != svc.Namespace || !labelsMatch(svc.Spec.Selector, labels) {
						continue
					}
					if podReady[podID] {
						endpoints++
					}
				}
			}
			health := evalService(svc, endpoints)
			detail := fmt.Sprintf("%s | ClusterIP %s | 端口 %s", svc.Spec.Type, svc.Spec.ClusterIP, strings.Join(ports, ", "))
			addNode(&topoNode{
				ID: id, Kind: "service", Ns: svc.Namespace, Name: svc.Name,
				Purpose: purposeFor("service", svc.Namespace, svc.Name, svc.Labels),
				Detail:  detail, Labels: svc.Labels,
				Extra: map[string]string{
					"type": string(svc.Spec.Type), "clusterIP": svc.Spec.ClusterIP,
					"ports": strings.Join(ports, ","), "nodePort": extractNodePort(&svcs.Items[i]),
					"endpoints": fmt.Sprint(endpoints),
					"selector":  mapToSelectorString(svc.Spec.Selector),
				},
				Status: health.Status, StatusText: health.Text, Reason: health.Reason, Badges: health.Badges,
			})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("获取 Service 失败: %w", err)
	}

	// Service → Pod（selector 匹配；Headless/无 selector 的跳过）
	for svcID, svc := range svcSelectorIndex(res) {
		svcParts := strings.Split(svcID, "/")
		svcNs := ""
		if len(svcParts) > 1 {
			svcNs = svcParts[1]
		}
		for podID, labels := range podLabels {
			if podNsName(podID) != svcNs || !labelsMatch(svc, labels) {
				continue
			}
			addEdge(svcID, podID, "selector")
		}
	}

	// ---- Secret（含 TLS 证书）：先建索引，供 Ingress 校验证书 ----
	secretByKey := map[string]*corev1.Secret{}
	err = listNS(func(ns string) error {
		secrets, err := cl.Clientset.CoreV1().Secrets(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil
		}
		for i := range secrets.Items {
			s := &secrets.Items[i]
			secretByKey[s.Namespace+"/"+s.Name] = s
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("获取 Secret 失败: %w", err)
	}

	// ---- Ingress ----
	err = listNS(func(ns string) error {
		ings, err := cl.Clientset.NetworkingV1().Ingresses(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil
		}
		for i := range ings.Items {
			ing := &ings.Items[i]
			id := "ingress/" + ing.Namespace + "/" + ing.Name
			hosts := []string{}
			for _, r := range ing.Spec.Rules {
				if r.Host != "" {
					hosts = append(hosts, r.Host)
				}
			}
			cls := ""
			if ing.Spec.IngressClassName != nil {
				cls = *ing.Spec.IngressClassName
			}
			// TLS 证书
			tlsMissing := []string{}
			certExpiring := []string{}
			for _, t := range ing.Spec.TLS {
				if t.SecretName != "" {
					addEdge(id, "cert/"+ing.Namespace+"/"+t.SecretName, "tls")
					sec, ok := secretByKey[ing.Namespace+"/"+t.SecretName]
					if !ok {
						tlsMissing = append(tlsMissing, t.SecretName)
					} else if pem, ok := sec.Data["tls.crt"]; ok {
						if h := evalCert(pem); h.Status != statusHealthy {
							if h.Status == statusCritical {
								tlsMissing = append(tlsMissing, t.SecretName+"（已过期）")
							} else {
								certExpiring = append(certExpiring, t.SecretName)
							}
						}
					}
				}
				hosts = append(hosts, t.Hosts...)
			}
			health := evalIngress(ing, tlsMissing, certExpiring)
			addNode(&topoNode{
				ID: id, Kind: "ingress", Ns: ing.Namespace, Name: ing.Name,
				Purpose: purposeFor("ingress", ing.Namespace, ing.Name, ing.Labels),
				Detail:  fmt.Sprintf("Host: %s | Class: %s", strings.Join(hosts, ", "), cls),
				Labels:  ing.Labels,
				Extra:   map[string]string{"hosts": strings.Join(hosts, ","), "class": cls},
				Status:  health.Status, StatusText: health.Text, Reason: health.Reason, Badges: health.Badges,
			})
			// 后端 Service
			backend := func(b *networkingv1.IngressServiceBackend) {
				if b != nil && b.Name != "" {
					tgt := "service/" + ing.Namespace + "/" + b.Name
					addEdge(id, tgt, "backend")
				}
			}
			if ing.Spec.DefaultBackend != nil && ing.Spec.DefaultBackend.Service != nil {
				backend(ing.Spec.DefaultBackend.Service)
			}
			for _, r := range ing.Spec.Rules {
				if r.HTTP == nil {
					continue
				}
				for _, p := range r.HTTP.Paths {
					if p.Backend.Service != nil {
						backend(p.Backend.Service)
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("获取 Ingress 失败: %w", err)
	}

	// ---- Secret 节点（TLS 证书 + 被 Pod 引用的密钥）----
	for key, s := range secretByKey {
		ns, name := splitKey(key)
		isTLS := s.Type == corev1.SecretTypeTLS
		referenced := false
		for _, e := range res.Edges {
			if e.To == "cert/"+ns+"/"+name || e.To == "secret/"+ns+"/"+name {
				referenced = true
				break
			}
		}
		if !isTLS && !referenced {
			continue // 系统密钥太多，不展示
		}
		id := "secret/" + ns + "/" + name
		kindName := "secret"
		purpose := purposeFor("secret", ns, name, s.Labels)
		health := healthInfo{Status: statusHealthy, Text: "已挂载"}
		if isTLS {
			id = "cert/" + ns + "/" + name
			kindName = "cert"
			purpose = "TLS 证书（供 Ingress HTTPS 使用）：" + purpose
			if pem, ok := s.Data["tls.crt"]; ok {
				health = evalCert(pem)
			} else {
				health = healthInfo{Status: statusWarning, Text: "缺少 tls.crt"}
			}
		}
		addNode(&topoNode{
			ID: id, Kind: kindName, Ns: ns, Name: name,
			Purpose: purpose, Detail: fmt.Sprintf("类型 %s | %d 个数据项", s.Type, len(s.Data)),
			Status: health.Status, StatusText: health.Text, Reason: health.Reason, Badges: health.Badges,
		})
	}

	// ---- ConfigMap（仅展示被引用的，减少噪音）----
	err = listNS(func(ns string) error {
		cms, err := cl.Clientset.CoreV1().ConfigMaps(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil
		}
		refSet := map[string]bool{}
		for _, e := range res.Edges {
			if strings.HasPrefix(e.To, "configmap/") {
				refSet[e.To] = true
			}
		}
		for i := range cms.Items {
			cm := &cms.Items[i]
			id := "configmap/" + cm.Namespace + "/" + cm.Name
			if !refSet[id] {
				continue
			}
			addNode(&topoNode{
				ID: id, Kind: "configmap", Ns: cm.Namespace, Name: cm.Name,
				Purpose: purposeFor("configmap", cm.Namespace, cm.Name, cm.Labels),
				Detail:  fmt.Sprintf("%d 个数据项", len(cm.Data)),
				Status:  statusHealthy, StatusText: "已挂载",
			})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("获取 ConfigMap 失败: %w", err)
	}

	// ---- PVC（仅被引用的）----
	err = listNS(func(ns string) error {
		pvcs, err := cl.Clientset.CoreV1().PersistentVolumeClaims(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil
		}
		refSet := map[string]bool{}
		for _, e := range res.Edges {
			if strings.HasPrefix(e.To, "pvc/") {
				refSet[e.To] = true
			}
		}
		for i := range pvcs.Items {
			pvc := &pvcs.Items[i]
			id := "pvc/" + pvc.Namespace + "/" + pvc.Name
			if !refSet[id] {
				continue
			}
			size := pvc.Spec.Resources.Requests[corev1.ResourceStorage]
			health := evalPVC(string(pvc.Status.Phase))
			scName := storageClassName(pvc)
			addNode(&topoNode{
				ID: id, Kind: "pvc", Ns: pvc.Namespace, Name: pvc.Name,
				Purpose: purposeFor("pvc", pvc.Namespace, pvc.Name, pvc.Labels),
				Detail:  fmt.Sprintf("%s | %s | SC: %s", pvc.Status.Phase, size.String(), scName),
				Extra:   map[string]string{"phase": string(pvc.Status.Phase), "size": size.String(), "storageClass": scName},
				Status:  health.Status, StatusText: health.Text, Reason: health.Reason, Badges: health.Badges,
			})
			if pvc.Spec.StorageClassName != nil && *pvc.Spec.StorageClassName != "" {
				addEdge(id, "storageclass/"+*pvc.Spec.StorageClassName, "provision")
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("获取 PVC 失败: %w", err)
	}

	// ---- StorageClass（仅展示被引用的）----
	scList, err := cl.Clientset.StorageV1().StorageClasses().List(ctx, metav1.ListOptions{})
	if err == nil {
		usedSC := map[string]bool{}
		for _, e := range res.Edges {
			if strings.HasPrefix(e.To, "storageclass/") {
				usedSC[strings.TrimPrefix(e.To, "storageclass/")] = true
			}
		}
		for i := range scList.Items {
			sc := &scList.Items[i]
			if !usedSC[sc.Name] {
				continue
			}
			health := evalStorageClass(sc)
			reclaim := string(corev1.PersistentVolumeReclaimDelete)
			if sc.ReclaimPolicy != nil {
				reclaim = string(*sc.ReclaimPolicy)
			}
			addNode(&topoNode{
				ID: "storageclass/" + sc.Name, Kind: "storageclass", Ns: "", Name: sc.Name,
				Purpose: purposeFor("storageclass", "", sc.Name, sc.Labels),
				Detail:  fmt.Sprintf("%s | 回收 %s", sc.Provisioner, reclaim),
				Extra:   map[string]string{"provisioner": sc.Provisioner, "reclaimPolicy": reclaim},
				Status:  health.Status, StatusText: health.Text, Reason: health.Reason, Badges: health.Badges,
			})
		}
	}

	// ---- Node（只展示承载了本范围内 Pod 的节点）----
	if len(usedNodes) > 0 {
		nodeList, err := cl.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
		if err == nil {
			for i := range nodeList.Items {
				n := &nodeList.Items[i]
				if !usedNodes[n.Name] {
					continue
				}
				health := evalNode(n)
				role := nodeRole(n.Labels)
				addNode(&topoNode{
					ID: "node/" + n.Name, Kind: "node", Ns: "", Name: n.Name,
					Purpose: purposeFor("node", "", n.Name, n.Labels),
					Detail:  fmt.Sprintf("%s | %s | %s", role, n.Status.NodeInfo.KubeletVersion, n.Status.NodeInfo.OSImage),
					Labels:  n.Labels,
					Extra: map[string]string{
						"role": role, "kubeletVersion": n.Status.NodeInfo.KubeletVersion,
						"osImage": n.Status.NodeInfo.OSImage, "internalIP": nodeInternalIP(n),
						"unschedulable": fmt.Sprint(n.Spec.Unschedulable),
					},
					Status: health.Status, StatusText: health.Text, Reason: health.Reason, Badges: health.Badges,
				})
			}
		}
	}

	sort.Slice(res.Nodes, func(i, j int) bool {
		if res.Nodes[i].Ns != res.Nodes[j].Ns {
			return res.Nodes[i].Ns < res.Nodes[j].Ns
		}
		if res.Nodes[i].Kind != res.Nodes[j].Kind {
			return kindOrder(res.Nodes[i].Kind) < kindOrder(res.Nodes[j].Kind)
		}
		return res.Nodes[i].Name < res.Nodes[j].Name
	})
	// 问题清单：严重优先，其次按名称
	sort.SliceStable(res.Problems, func(i, j int) bool {
		if res.Problems[i].Status != res.Problems[j].Status {
			return res.Problems[i].Status == statusCritical
		}
		return res.Problems[i].Name < res.Problems[j].Name
	})
	res.GeneratedAt = time.Now().Format(time.RFC3339)
	return res, nil
}

// mapToSelectorString 把 selector map 序列化为 "k=v,k2=v2"
func mapToSelectorString(sel map[string]string) string {
	if len(sel) == 0 {
		return ""
	}
	parts := []string{}
	for k, v := range sel {
		parts = append(parts, k+"="+v)
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

// svcSelectorIndex 收集 Service 的 selector（按 service ID 索引）
func svcSelectorIndex(res *topoResult) map[string]map[string]string {
	// 拓扑节点里已带上 selector 信息，这里直接按节点重建索引
	out := map[string]map[string]string{}
	for _, n := range res.Nodes {
		if n.Kind != "service" {
			continue
		}
		if sel, ok := n.Extra["selector"]; ok && sel != "" {
			m := map[string]string{}
			for _, kv := range strings.Split(sel, ",") {
				if p := strings.SplitN(kv, "=", 2); len(p) == 2 {
					m[p[0]] = p[1]
				}
			}
			out[n.ID] = m
		}
	}
	return out
}

func kindOrder(k string) int {
	switch k {
	case "ingress":
		return 0
	case "service":
		return 1
	case "deployment", "statefulset", "daemonset":
		return 2
	case "pod":
		return 3
	case "node":
		return 4
	case "cert":
		return 5
	case "configmap":
		return 6
	case "secret":
		return 7
	case "pvc":
		return 8
	case "storageclass":
		return 9
	}
	return 10
}

func labelsMatch(selector, labels map[string]string) bool {
	for k, v := range selector {
		if labels[k] != v {
			return false
		}
	}
	return true
}

func extractNodePort(svc *corev1.Service) string {
	for _, p := range svc.Spec.Ports {
		if p.NodePort > 0 {
			return fmt.Sprint(int(p.NodePort))
		}
	}
	return ""
}

func storageClassName(pvc *corev1.PersistentVolumeClaim) string {
	if pvc.Spec.StorageClassName != nil {
		return *pvc.Spec.StorageClassName
	}
	return "(default)"
}

// podConditionTrue 判断 Pod 条件是否为 True
func podConditionTrue(p *corev1.Pod, t corev1.PodConditionType) bool {
	for _, c := range p.Status.Conditions {
		if c.Type == t {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

// podStartTime 返回 Pod 启动时间（优先用 container 启动时间，其次用创建时间）
func podStartTime(p *corev1.Pod) string {
	for _, cs := range p.Status.ContainerStatuses {
		if cs.State.Running != nil {
			return cs.State.Running.StartedAt.Format(time.RFC3339)
		}
	}
	return p.CreationTimestamp.Format(time.RFC3339)
}

// podNsName 从 pod ID 解析命名空间
func podNsName(podID string) string {
	parts := strings.Split(podID, "/")
	if len(parts) > 1 {
		return parts[1]
	}
	return ""
}

// splitKey 拆分 "ns/name"
func splitKey(k string) (string, string) {
	parts := strings.SplitN(k, "/", 2)
	if len(parts) == 2 {
		return parts[0], parts[1]
	}
	return "", k
}

// nodeRole 从标签推断节点角色
func nodeRole(labels map[string]string) string {
	for _, k := range []string{"node-role.kubernetes.io/control-plane", "node-role.kubernetes.io/master", "node-role.kubernetes.io/controlplane"} {
		if _, ok := labels[k]; ok {
			return "控制平面"
		}
	}
	for k := range labels {
		if strings.HasPrefix(k, "node-role.kubernetes.io/") {
			return strings.TrimPrefix(k, "node-role.kubernetes.io/")
		}
	}
	return "工作节点"
}

// nodeInternalIP 取节点内部 IP
func nodeInternalIP(n *corev1.Node) string {
	for _, a := range n.Status.Addresses {
		if a.Type == corev1.NodeInternalIP {
			return a.Address
		}
	}
	return ""
}
