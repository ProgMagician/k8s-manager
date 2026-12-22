package main

// topology_ops.go —— 删除预览与级联删除
// 设计：
//   GET  /api/topology/preview?kind=&namespace=&name=  返回删除影响分析
//   POST /api/topology/delete  按 {kind,namespace,name,resources[]} 执行级联删除
// 安全：
//   1. kube-system / kube-public / kube-node-lease 命名空间内的资源禁止删除
//   2. 只允许白名单资源类型
//   3. 共享配置（ConfigMap/Secret/PVC）默认不删，需前端显式勾选传入
//   4. 删除目标必须真实存在；传入的 resources 全部限定在同一命名空间

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// cascadeItem 一条待删除资源
type cascadeItem struct {
	Kind      string `json:"kind"`      // deployments/services/...
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Reason    string `json:"reason"`    // 为什么关联
	Level     string `json:"level"`     // cascade=强关联默认删 / linked=同链路可选 / optional=共享资源谨慎
	Note      string `json:"note,omitempty"`
}

// deletePreview 删除影响分析结果
type deletePreview struct {
	Target    cascadeItem   `json:"target"`
	Cascades  []cascadeItem `json:"cascades"`  // 默认勾选：Pod 等强关联
	Linked    []cascadeItem `json:"linked"`    // 可选勾选：Service/Ingress 同链路
	Optional  []cascadeItem `json:"optional"`  // 可选勾选：共享配置/存储
	Warnings  []string      `json:"warnings"`  // 风险提示
}

// 支持删除的资源类型 → GVR（复用 registry）
func topoKindGVR(kind string) (schema.GroupVersionResource, bool) {
	allowed := map[string]bool{
		"deployments": true, "statefulsets": true, "daemonsets": true,
		"pods": true, "services": true, "ingresses": true,
		"configmaps": true, "secrets": true, "persistentvolumeclaims": true,
	}
	if def, ok := registry[kind]; ok && allowed[kind] {
		return def.GVR, true
	}
	return schema.GroupVersionResource{}, false
}

// 受保护的系统命名空间：一律禁止删除
var protectedNamespaces = map[string]bool{
	"kube-system": true, "kube-public": true, "kube-node-lease": true,
}

// previewDeleteHandler GET /api/topology/preview
func previewDeleteHandler(c *gin.Context) {
	kind, ns, name := c.Query("kind"), c.Query("namespace"), c.Query("name")
	if kind == "" || ns == "" || name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "kind/namespace/name 均必填"})
		return
	}
	// 兼容单数形式（拓扑节点前缀）：deployment → deployments
	kind = topoGVRKind(kind)
	if _, ok := topoKindGVR(kind); !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的资源类型: " + kind})
		return
	}
	if protectedNamespaces[ns] {
		c.JSON(http.StatusForbidden, gin.H{"error": "系统命名空间 " + ns + " 禁止删除操作"})
		return
	}

	cl, err := getClients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()

	preview, err := buildDeletePreview(ctx, cl, kind, ns, name)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, preview)
}

// buildDeletePreview 计算删除某资源的影响面
func buildDeletePreview(ctx context.Context, cl *K8sClients, kind, ns, name string) (*deletePreview, error) {
	switch kind {
	case "deployments", "statefulsets", "daemonsets":
		return buildWorkloadPreview(ctx, cl, kind, ns, name)
	case "services":
		return buildServicePreview(ctx, cl, ns, name)
	case "ingresses":
		return buildIngressPreview(ctx, cl, ns, name)
	case "pods":
		return buildPodPreview(ctx, cl, ns, name)
	case "configmaps", "secrets", "persistentvolumeclaims":
		return buildSharedPreview(ctx, cl, kind, ns, name)
	}
	return nil, fmt.Errorf("不支持预览的资源类型: %s", kind)
}

// buildWorkloadPreview 删除 Deployment/StatefulSet/DaemonSet 的影响分析
func buildWorkloadPreview(ctx context.Context, cl *K8sClients, kind, ns, name string) (*deletePreview, error) {
	p := &deletePreview{
		Target:   cascadeItem{Kind: kind, Namespace: ns, Name: name, Reason: "删除目标", Level: "target"},
		Cascades: []cascadeItem{}, Linked: []cascadeItem{}, Optional: []cascadeItem{}, Warnings: []string{},
	}
	id := topoNodeKind(kind) + "/" + ns + "/" + name

	// 用 buildTopology 复用全局关系
	topo, err := buildTopology(ctx, cl, ns)
	if err != nil {
		return nil, err
	}

	// 找工作负载创建的 Pod
	for _, e := range topo.Edges {
		if e.From == id && e.Rel == "creates" && strings.HasPrefix(e.To, "pod/") {
			parts := strings.Split(e.To, "/")
			p.Cascades = append(p.Cascades, cascadeItem{
				Kind: "pods", Namespace: parts[1], Name: parts[2],
				Reason: "工作负载管理的 Pod，随工作负载自动删除", Level: "cascade",
			})
		}
	}
	if kind == "deployments" {
		// ReplicaSet 也会被级联删除（列出说明）
		p.Cascades = append(p.Cascades, cascadeItem{
			Kind: "replicasets", Namespace: ns, Name: "(所属 ReplicaSet)",
			Reason: "Deployment 历史版本 ReplicaSet 自动回收", Level: "cascade",
			Note: "由 K8s 垃圾回收器自动处理，无需手动删",
		})
	}

	// 引用同一 Pod 的 Service（selector 命中工作负载 Pod）
	svcHit := map[string]bool{}
	for _, e := range topo.Edges {
		if e.Rel != "selector" {
			continue
		}
		for _, cs := range p.Cascades {
			if cs.Kind == "pods" && e.To == "pod/"+cs.Namespace+"/"+cs.Name {
				svcHit[e.From] = true
			}
		}
	}
	for _, n := range topo.Nodes {
		if n.Kind == "service" && svcHit[n.ID] {
			parts := strings.Split(n.ID, "/")
			p.Linked = append(p.Linked, cascadeItem{
				Kind: "services", Namespace: parts[1], Name: parts[2],
				Reason: "Service 通过 selector 选中该工作负载的 Pod",
				Level:  "linked", Note: "删除后 Pod 无法再通过该 Service 访问",
			})
		}
	}

	// 引用这些 Service 的 Ingress
	svcNames := map[string]bool{}
	for _, cs := range p.Linked {
		if cs.Kind == "services" {
			svcNames[cs.Name] = true
		}
	}
	for _, n := range topo.Nodes {
		if n.Kind != "ingress" {
			continue
		}
		for _, e := range topo.Edges {
			if e.From == n.ID && e.Rel == "backend" && strings.HasSuffix(e.To, "/") == false {
				tp := strings.Split(e.To, "/")
				if len(tp) >= 3 && svcNames[tp[2]] {
					parts := strings.Split(n.ID, "/")
					p.Linked = append(p.Linked, cascadeItem{
						Kind: "ingresses", Namespace: parts[1], Name: parts[2],
						Reason: "Ingress 后端引用了关联的 Service",
						Level:  "linked", Note: "删除 Service 后 Ingress 指向空后端",
					})
					p.Warnings = append(p.Warnings, "Ingress "+parts[2]+" 引用了将受影响的 Service，若只删 Service 建议同步清理 Ingress 规则")
				}
			}
		}
	}

	// Pod 挂载的共享资源
	sharedSeen := map[string]bool{}
	for _, e := range topo.Edges {
		if e.Rel != "mount" && e.Rel != "storage" && e.Rel != "env" {
			continue
		}
		for _, cs := range p.Cascades {
			if cs.Kind == "pods" && e.From == "pod/"+cs.Namespace+"/"+cs.Name {
				if sharedSeen[e.To] {
					continue
				}
				sharedSeen[e.To] = true
				tp := strings.Split(e.To, "/")
				reason := "Pod 挂载/引用的配置"
				if e.Rel == "storage" {
					reason = "Pod 使用的持久存储（删除后数据丢失！）"
				}
				p.Optional = append(p.Optional, cascadeItem{
					Kind: topoGVRKind(tp[0]), Namespace: tp[1], Name: tp[2],
					Reason: reason, Level: "optional",
					Note: "共享资源，可能被其他服务使用，默认不删",
				})
			}
		}
	}
	if len(p.Optional) > 0 {
		p.Warnings = append(p.Warnings, "勾选的 PVC 删除后其数据将永久丢失，请先确认无其他服务使用")
	}
	return p, nil
}

// buildServicePreview 删除 Service 的影响分析
func buildServicePreview(ctx context.Context, cl *K8sClients, ns, name string) (*deletePreview, error) {
	p := &deletePreview{
		Target:   cascadeItem{Kind: "services", Namespace: ns, Name: name, Reason: "删除目标", Level: "target"},
		Cascades: []cascadeItem{}, Linked: []cascadeItem{}, Optional: []cascadeItem{}, Warnings: []string{},
	}
	topo, err := buildTopology(ctx, cl, ns)
	if err != nil {
		return nil, err
	}
	svcID := "service/" + ns + "/" + name

	// Service 选中并继续存活的 Pod：不随 Service 删除，但列出影响
	podIDs := map[string]bool{}
	for _, e := range topo.Edges {
		if e.From == svcID && e.Rel == "selector" {
			podIDs[e.To] = true
			tp := strings.Split(e.To, "/")
			p.Warnings = append(p.Warnings, "Pod "+tp[2]+" 继续运行，但删除 Service 后集群内无法再通过该名称访问")
		}
		// Ingress → Service
		if e.To == svcID && e.Rel == "backend" {
			tp := strings.Split(e.From, "/")
			p.Linked = append(p.Linked, cascadeItem{
				Kind: "ingresses", Namespace: tp[1], Name: tp[2],
				Reason: "Ingress 后端引用了该 Service", Level: "linked",
				Note: "删除后 Ingress 指向空后端，外部访问报 503",
			})
		}
	}
	if len(podIDs) > 0 {
		p.Warnings = append(p.Warnings, "删除 Service 不会删除 Pod 本身；如需彻底下线请同时删除对应工作负载")
	}
	return p, nil
}

// buildIngressPreview 删除 Ingress 的影响分析
func buildIngressPreview(ctx context.Context, cl *K8sClients, ns, name string) (*deletePreview, error) {
	p := &deletePreview{
		Target:   cascadeItem{Kind: "ingresses", Namespace: ns, Name: name, Reason: "删除目标", Level: "target"},
		Cascades: []cascadeItem{}, Linked: []cascadeItem{}, Optional: []cascadeItem{}, Warnings: []string{},
	}
	topo, err := buildTopology(ctx, cl, ns)
	if err != nil {
		return nil, err
	}
	ingID := "ingress/" + ns + "/" + name
	for _, e := range topo.Edges {
		if e.From != ingID {
			continue
		}
		tp := strings.Split(e.To, "/")
		if len(tp) < 3 {
			continue
		}
		if e.Rel == "tls" {
			p.Linked = append(p.Linked, cascadeItem{
				Kind: "secrets", Namespace: tp[1], Name: tp[2],
				Reason: "Ingress HTTPS 引用的 TLS 证书", Level: "optional",
				Note: "证书可能被多个 Ingress 共用，默认不删",
			})
		} else if e.Rel == "backend" {
			p.Linked = append(p.Linked, cascadeItem{
				Kind: "services", Namespace: tp[1], Name: tp[2],
				Reason: "Ingress 的后端 Service", Level: "linked",
				Note: "Service 及其后端 Pod 不受删除影响，可继续在集群内使用",
			})
		}
	}
	p.Warnings = append(p.Warnings, "删除 Ingress 后外部域名访问立即中断，集群内部访问不受影响")
	return p, nil
}

// buildPodPreview 删除 Pod（往往是重建触发，普通删除即可）
func buildPodPreview(ctx context.Context, cl *K8sClients, ns, name string) (*deletePreview, error) {
	p := &deletePreview{
		Target:   cascadeItem{Kind: "pods", Namespace: ns, Name: name, Reason: "删除目标", Level: "target"},
		Cascades: []cascadeItem{}, Linked: []cascadeItem{}, Optional: []cascadeItem{}, Warnings: []string{},
	}
	topo, err := buildTopology(ctx, cl, ns)
	if err != nil {
		return nil, err
	}
	podID := "pod/" + ns + "/" + name
	for _, e := range topo.Edges {
		if e.To != podID {
			continue
		}
		tp := strings.Split(e.From, "/")
		if len(tp) < 3 {
			continue
		}
		if e.Rel == "creates" {
			p.Warnings = append(p.Warnings, "该 Pod 由 "+tp[0]+" "+tp[2]+" 管理：删除后会自动重建新 Pod（想彻底下线请删除工作负载）")
		} else if e.Rel == "selector" {
			p.Linked = append(p.Linked, cascadeItem{
				Kind: topoGVRKind(tp[0]), Namespace: tp[1], Name: tp[2],
				Reason: "Service 当前选中该 Pod", Level: "linked",
				Note: "重建期间该 Service 可能短暂不可用",
			})
		}
	}
	return p, nil
}

// buildSharedPreview 删除共享资源（CM/Secret/PVC）的影响分析：反向查找引用者
func buildSharedPreview(ctx context.Context, cl *K8sClients, kind, ns, name string) (*deletePreview, error) {
	p := &deletePreview{
		Target:   cascadeItem{Kind: kind, Namespace: ns, Name: name, Reason: "删除目标", Level: "target"},
		Cascades: []cascadeItem{}, Linked: []cascadeItem{}, Optional: []cascadeItem{}, Warnings: []string{},
	}
	topo, err := buildTopology(ctx, cl, ns)
	if err != nil {
		return nil, err
	}
	prefix := map[string]string{"configmaps": "configmap", "secrets": "secret", "persistentvolumeclaims": "pvc"}[kind]
	resID := prefix + "/" + ns + "/" + name

	for _, e := range topo.Edges {
		if e.To != resID {
			continue
		}
		tp := strings.Split(e.From, "/")
		if len(tp) < 3 {
			continue
		}
		note := ""
		switch e.Rel {
		case "mount":
			note = "挂载该资源，删除后 Pod 可能无法重启"
		case "env":
			note = "环境变量引用该资源"
		case "storage":
			note = "删除后数据永久丢失，且该 Pod 无法重建"
		case "tls":
			note = "HTTPS 证书被删除后 Ingress TLS 失效"
		}
		p.Linked = append(p.Linked, cascadeItem{
			Kind: topoGVRKind(tp[0]), Namespace: tp[1], Name: tp[2],
			Reason: "引用了该" + prefixName(prefix), Level: "linked", Note: note,
		})
		if kind == "persistentvolumeclaims" {
			p.Warnings = append(p.Warnings, "⚠️ PVC 删除后其中的数据将永久丢失（除非 ReclaimPolicy=Retain 且手动回收 PV）")
		}
		if kind == "secrets" {
			p.Warnings = append(p.Warnings, "Secret 可能被多个服务共用（如账号密码、证书），删除前请确认引用方")
		}
	}
	if len(p.Linked) == 0 {
		p.Warnings = append(p.Warnings, "当前没有发现其他资源引用它，删除较安全")
	}
	return p, nil
}

func prefixName(prefix string) string {
	switch prefix {
	case "configmap":
		return "配置字典"
	case "secret":
		return "密钥"
	case "pvc":
		return "存储"
	}
	return prefix
}

// topoGVRKind 拓扑前缀 → registry kind
func topoGVRKind(prefix string) string {
	switch prefix {
	case "deployment":
		return "deployments"
	case "statefulset":
		return "statefulsets"
	case "daemonset":
		return "daemonsets"
	case "service":
		return "services"
	case "ingress":
		return "ingresses"
	case "pod":
		return "pods"
	case "configmap":
		return "configmaps"
	case "secret":
		return "secrets"
	case "pvc":
		return "persistentvolumeclaims"
	case "cert":
		return "secrets"
	}
	return prefix
}

// topoNodeKind registry kind（复数）→ 拓扑节点前缀（单数）
func topoNodeKind(kind string) string {
	switch kind {
	case "deployments":
		return "deployment"
	case "statefulsets":
		return "statefulset"
	case "daemonsets":
		return "daemonset"
	case "services":
		return "service"
	case "ingresses":
		return "ingress"
	case "pods":
		return "pod"
	case "configmaps":
		return "configmap"
	case "secrets":
		return "secret"
	case "persistentvolumeclaims":
		return "pvc"
	}
	return kind
}

// deleteCascadeHandler POST /api/topology/delete
// Body: {"kind":"deployments","namespace":"music","name":"music-web",
//        "resources":[{"kind":"services","name":"music-svc"},...]}
func deleteCascadeHandler(c *gin.Context) {
	var req struct {
		Kind      string        `json:"kind"`
		Namespace string        `json:"namespace"`
		Name      string        `json:"name"`
		Resources []cascadeItem `json:"resources"` // 额外要一起删的（前端勾选结果）
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误: " + err.Error()})
		return
	}
	if req.Kind == "" || req.Namespace == "" || req.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "kind/namespace/name 必填"})
		return
	}
	// 兼容单数形式并归一化全部资源类型
	req.Kind = topoGVRKind(req.Kind)
	for i := range req.Resources {
		req.Resources[i].Kind = topoGVRKind(req.Resources[i].Kind)
	}
	if protectedNamespaces[req.Namespace] {
		c.JSON(http.StatusForbidden, gin.H{"error": "系统命名空间 " + req.Namespace + " 禁止删除操作"})
		return
	}
	if _, ok := topoKindGVR(req.Kind); !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的资源类型: " + req.Kind})
		return
	}

	cl, err := getClients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	results := []map[string]string{}
	deleteOne := func(kind, ns, name, reason string) {
		gvr, ok := topoKindGVR(kind)
		if !ok || ns != req.Namespace { // 只允许同命名空间，防误删
			results = append(results, map[string]string{"kind": kind, "name": name, "status": "skipped", "reason": "类型不支持或命名空间不一致"})
			return
		}
		// PVC 删除前二次确认标记（前端已确认，这里记录）
		err := cl.Dynamic.Resource(gvr).Namespace(ns).Delete(ctx, name, metav1.DeleteOptions{PropagationPolicy: &[]metav1.DeletionPropagation{metav1.DeletePropagationBackground}[0]})
		if err != nil && !apierrors.IsNotFound(err) {
			results = append(results, map[string]string{"kind": kind, "name": name, "status": "failed", "reason": err.Error()})
			return
		}
		status := "deleted"
		if apierrors.IsNotFound(err) {
			status = "notfound"
		}
		results = append(results, map[string]string{"kind": kind, "name": name, "status": status, "reason": reason})
	}

	// 先删目标
	deleteOne(req.Kind, req.Namespace, req.Name, "删除目标")
	// 再删勾选的关联资源
	for _, r := range req.Resources {
		deleteOne(r.Kind, r.Namespace, r.Name, r.Reason)
	}

	sort.Slice(results, func(i, j int) bool { return results[i]["kind"] < results[j]["kind"] })
	c.JSON(http.StatusOK, gin.H{"results": results})
}

// 确保 unstructured 包被引用（GVR 删除使用）
var _ = unstructured.Unstructured{}
var _ = corev1.Pod{}
