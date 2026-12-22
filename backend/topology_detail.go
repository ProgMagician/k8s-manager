package main

// topology_detail.go —— 单个对象的运维详情
// GET /api/topology/detail?kind=&namespace=&name=
// 返回：概要、规格、容器明细、条件、事件、关联对象、原始 YAML
// 用途：拓扑图上点一下就能回答「这个 Pod 跑在哪、镜像什么、配了多少资源、重启几次、最近发生了什么」

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/yaml"
)

// ---------------- 返回结构 ----------------

type detailKV struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Warn  bool   `json:"warn,omitempty"`
}

type detailCondition struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

type detailEvent struct {
	Type    string `json:"type"`
	Reason  string `json:"reason"`
	Count   int    `json:"count"`
	Message string `json:"message,omitempty"`
	First   string `json:"first,omitempty"`
	Last    string `json:"last,omitempty"`
	Source  string `json:"source,omitempty"`
}

type detailRelation struct {
	Rel     string `json:"rel"`
	Dir     string `json:"dir"`
	Kind    string `json:"kind"`
	KindKey string `json:"kindKey"` // 拓扑 kind（前端点击跳转用）
	Ns      string `json:"ns"`
	Name    string `json:"name"`
}

type detailContainer struct {
	Name     string            `json:"name"`
	Image    string            `json:"image"`
	Tag      string            `json:"tag"`
	Ready    bool              `json:"ready"`
	Restarts int               `json:"restarts"`
	State    string            `json:"state"`
	Reason   string            `json:"reason,omitempty"`
	Requests map[string]string `json:"requests,omitempty"`
	Limits   map[string]string `json:"limits,omitempty"`
}

type topologyDetail struct {
	Kind       string            `json:"kind"`
	KindName   string            `json:"kindName"`
	Namespace  string            `json:"namespace"`
	Name       string            `json:"name"`
	Purpose    string            `json:"purpose"`
	Status     string            `json:"status"`
	StatusText string            `json:"statusText"`
	Reason     string            `json:"reason,omitempty"`
	Badges     []string          `json:"badges,omitempty"`
	Summary    []detailKV        `json:"summary"`
	Spec       []detailKV        `json:"spec"`
	Containers []detailContainer `json:"containers,omitempty"`
	Conditions []detailCondition `json:"conditions,omitempty"`
	Events     []detailEvent     `json:"events,omitempty"`
	Relations  []detailRelation  `json:"relations,omitempty"`
	YAML       string            `json:"yaml,omitempty"`
}

// topoKindNames 拓扑 kind → 中文名
var topoKindNames = map[string]string{
	"deployment": "Deployment", "statefulset": "StatefulSet", "daemonset": "DaemonSet",
	"pod": "Pod", "service": "Service", "ingress": "Ingress", "cert": "TLS 证书",
	"secret": "Secret", "configmap": "ConfigMap", "pvc": "PVC",
	"storageclass": "StorageClass", "node": "Node",
}

// relLabels 关系类型 → 中文
var relLabels = map[string]string{
	"creates": "创建/管理", "selector": "Service 选中", "backend": "Ingress 后端",
	"tls": "TLS 证书引用", "mount": "挂载配置", "env": "环境变量引用",
	"storage": "持久存储", "schedule": "调度到节点", "provision": "存储供应",
}

// ---------------- 入口 ----------------

func topologyDetailHandler(c *gin.Context) {
	kind, ns, name := c.Query("kind"), c.Query("namespace"), c.Query("name")
	if kind == "" || name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "kind 与 name 必填"})
		return
	}
	cl, err := getClients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	d, err := buildTopologyDetail(ctx, cl, kind, ns, name)
	if err != nil {
		if apierrors.IsNotFound(err) {
			c.JSON(http.StatusNotFound, gin.H{"error": "资源不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, d)
}

// buildTopologyDetail 按类型分发
func buildTopologyDetail(ctx context.Context, cl *K8sClients, kind, ns, name string) (*topologyDetail, error) {
	d := &topologyDetail{
		Kind: kind, KindName: topoKindNames[kind], Namespace: ns, Name: name,
		Summary: []detailKV{}, Spec: []detailKV{}, Conditions: []detailCondition{},
		Events: []detailEvent{}, Relations: []detailRelation{},
	}
	var err error
	switch kind {
	case "pod":
		err = fillPodDetail(ctx, cl, d, ns, name)
	case "deployment":
		err = fillWorkloadDetail(ctx, cl, d, "deployment", ns, name)
	case "statefulset":
		err = fillWorkloadDetail(ctx, cl, d, "statefulset", ns, name)
	case "daemonset":
		err = fillWorkloadDetail(ctx, cl, d, "daemonset", ns, name)
	case "node":
		err = fillNodeDetail(ctx, cl, d, name)
	case "service":
		err = fillServiceDetail(ctx, cl, d, ns, name)
	case "ingress":
		err = fillIngressDetail(ctx, cl, d, ns, name)
	case "pvc":
		err = fillPVCDetail(ctx, cl, d, ns, name)
	case "configmap", "secret", "cert":
		err = fillConfigDetail(ctx, cl, d, kind, ns, name)
	case "storageclass":
		err = fillStorageClassDetail(ctx, cl, d, name)
	default:
		return nil, fmt.Errorf("不支持的资源类型: %s", kind)
	}
	if err != nil {
		return nil, err
	}
	// 关联对象（来自拓扑关系）
	id := kind + "/" + ns + "/" + name
	if kind == "node" || kind == "storageclass" {
		id = kind + "/" + name
	}
	if err := fillRelations(ctx, cl, d, id, ns); err != nil {
		return nil, err
	}
	d.YAML = topoObjectYAML(ctx, cl, kind, ns, name)
	return d, nil
}

// ---------------- Pod ----------------

func fillPodDetail(ctx context.Context, cl *K8sClients, d *topologyDetail, ns, name string) error {
	pod, err := cl.Clientset.CoreV1().Pods(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	health, restarts := evalPod(pod)
	d.Status, d.StatusText, d.Reason, d.Badges = health.Status, health.Text, health.Reason, health.Badges
	d.Purpose = purposeFor("pod", ns, name, pod.Labels)

	d.Summary = append(d.Summary,
		detailKV{Label: "状态", Value: string(pod.Status.Phase) + " / " + health.Text, Warn: health.Status != statusHealthy},
		detailKV{Label: "所在节点", Value: pod.Spec.NodeName},
		detailKV{Label: "Pod IP", Value: pod.Status.PodIP},
		detailKV{Label: "QoS 等级", Value: string(pod.Status.QOSClass)},
		detailKV{Label: "重启次数", Value: fmt.Sprint(restarts), Warn: restarts >= 3},
		detailKV{Label: "运行时长", Value: durationText(time.Since(podStartTimeObj(pod)))},
		detailKV{Label: "创建时间", Value: pod.CreationTimestamp.Format("2006-01-02 15:04:05")},
		detailKV{Label: "命名空间", Value: ns},
	)
	if pod.Spec.ServiceAccountName != "" {
		d.Summary = append(d.Summary, detailKV{Label: "服务账号", Value: pod.Spec.ServiceAccountName})
	}
	if pod.Spec.HostNetwork {
		d.Summary = append(d.Summary, detailKV{Label: "网络模式", Value: "hostNetwork"})
	}
	priority := ""
	if pod.Spec.Priority != nil {
		priority = fmt.Sprint(*pod.Spec.Priority)
	}
	d.Spec = append(d.Spec,
		detailKV{Label: "容器数", Value: fmt.Sprint(len(pod.Spec.Containers))},
		detailKV{Label: "初始化容器", Value: fmt.Sprint(len(pod.Spec.InitContainers))},
		detailKV{Label: "拉取策略", Value: string(pod.Spec.Containers[0].ImagePullPolicy)},
		detailKV{Label: "优先级", Value: priority},
	)
	if len(pod.Spec.NodeSelector) > 0 {
		d.Spec = append(d.Spec, detailKV{Label: "节点选择器", Value: mapToSelectorString(pod.Spec.NodeSelector)})
	}
	if len(pod.Spec.Tolerations) > 0 {
		tol := []string{}
		for _, t := range pod.Spec.Tolerations {
			tol = append(tol, t.Key)
		}
		d.Spec = append(d.Spec, detailKV{Label: "容忍污点", Value: strings.Join(tol, ", ")})
	}

	// 容器明细
	statusByName := map[string]corev1.ContainerStatus{}
	for _, cs := range pod.Status.ContainerStatuses {
		statusByName[cs.Name] = cs
	}
	for _, ct := range pod.Spec.Containers {
		cs := statusByName[ct.Name]
		state, reason := "Unknown", ""
		if cs.State.Running != nil {
			state = "Running"
		} else if cs.State.Waiting != nil {
			state, reason = "Waiting", cs.State.Waiting.Reason
		} else if cs.State.Terminated != nil {
			state, reason = "Terminated", cs.State.Terminated.Reason
		}
		d.Containers = append(d.Containers, detailContainer{
			Name: ct.Name, Image: ct.Image, Tag: imageTag(ct.Image),
			Ready: cs.Ready, Restarts: int(cs.RestartCount), State: state, Reason: reason,
			Requests: quantityMap(ct.Resources.Requests), Limits: quantityMap(ct.Resources.Limits),
		})
	}
	for _, c := range pod.Status.Conditions {
		d.Conditions = append(d.Conditions, detailCondition{
			Type: string(c.Type), Status: string(c.Status), Reason: c.Reason, Message: c.Message,
		})
	}
	d.Events = fetchObjectEvents(ctx, cl, ns, "Pod", name)
	return nil
}

// podStartTimeObj 返回 Pod 启动时间点
func podStartTimeObj(p *corev1.Pod) time.Time {
	for _, cs := range p.Status.ContainerStatuses {
		if cs.State.Running != nil {
			return cs.State.Running.StartedAt.Time
		}
	}
	return p.CreationTimestamp.Time
}

// ---------------- 工作负载 ----------------

func fillWorkloadDetail(ctx context.Context, cl *K8sClients, d *topologyDetail, kind, ns, name string) error {
	var podSpec corev1.PodSpec
	var labels map[string]string
	var created time.Time
	var selector map[string]string
	var replicas int32
	var ready, available, updated int32
	var strategy string

	switch kind {
	case "deployment":
		o, err := cl.Clientset.AppsV1().Deployments(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		podSpec, labels, created = o.Spec.Template.Spec, o.Labels, o.CreationTimestamp.Time
		selector = o.Spec.Selector.MatchLabels
		if o.Spec.Replicas != nil {
			replicas = *o.Spec.Replicas
		}
		ready, available, updated = o.Status.ReadyReplicas, o.Status.AvailableReplicas, o.Status.UpdatedReplicas
		strategy = string(o.Spec.Strategy.Type)
	case "statefulset":
		o, err := cl.Clientset.AppsV1().StatefulSets(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		podSpec, labels, created = o.Spec.Template.Spec, o.Labels, o.CreationTimestamp.Time
		selector = o.Spec.Selector.MatchLabels
		if o.Spec.Replicas != nil {
			replicas = *o.Spec.Replicas
		}
		ready, available, updated = o.Status.ReadyReplicas, o.Status.AvailableReplicas, o.Status.UpdatedReplicas
		strategy = "OrderedReady"
	case "daemonset":
		o, err := cl.Clientset.AppsV1().DaemonSets(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		podSpec, labels, created = o.Spec.Template.Spec, o.Labels, o.CreationTimestamp.Time
		selector = o.Spec.Selector.MatchLabels
		replicas, ready, available, updated = o.Status.DesiredNumberScheduled, o.Status.NumberReady, o.Status.NumberAvailable, o.Status.UpdatedNumberScheduled
		strategy = "RollingUpdate"
	}

	health := evalReplicas(replicas, ready, available, updated)
	d.Status, d.StatusText, d.Reason, d.Badges = health.Status, health.Text, health.Reason, health.Badges
	d.Purpose = purposeFor(kind, ns, name, labels)

	d.Summary = append(d.Summary,
		detailKV{Label: "副本状态", Value: fmt.Sprintf("就绪 %d / 期望 %d / 可用 %d", ready, replicas, available), Warn: health.Status != statusHealthy},
		detailKV{Label: "更新中副本", Value: fmt.Sprint(updated)},
		detailKV{Label: "更新策略", Value: strategy},
		detailKV{Label: "选择器", Value: mapToSelectorString(selector)},
		detailKV{Label: "命名空间", Value: ns},
		detailKV{Label: "创建时间", Value: created.Format("2006-01-02 15:04:05")},
	)
	for _, ct := range podSpec.Containers {
		d.Spec = append(d.Spec, detailKV{Label: "容器 " + ct.Name, Value: ct.Image})
		if r := quantityMap(ct.Resources.Requests); len(r) > 0 {
			d.Spec = append(d.Spec, detailKV{Label: "  " + ct.Name + " requests", Value: quantityText(r)})
		}
		if l := quantityMap(ct.Resources.Limits); len(l) > 0 {
			d.Spec = append(d.Spec, detailKV{Label: "  " + ct.Name + " limits", Value: quantityText(l)})
		}
	}
	for _, ct := range podSpec.Containers {
		d.Containers = append(d.Containers, detailContainer{
			Name: ct.Name, Image: ct.Image, Tag: imageTag(ct.Image),
			Requests: quantityMap(ct.Resources.Requests), Limits: quantityMap(ct.Resources.Limits),
			State: "模板",
		})
	}
	d.Events = fetchObjectEvents(ctx, cl, ns, kindNameForKind(kind), name)
	return nil
}

// ---------------- 节点 ----------------

func fillNodeDetail(ctx context.Context, cl *K8sClients, d *topologyDetail, name string) error {
	n, err := cl.Clientset.CoreV1().Nodes().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	health := evalNode(n)
	d.Status, d.StatusText, d.Reason, d.Badges = health.Status, health.Text, health.Reason, health.Badges
	d.Purpose = purposeFor("node", "", name, n.Labels)

	cpuCap := n.Status.Capacity[corev1.ResourceCPU]
	memCap := n.Status.Capacity[corev1.ResourceMemory]
	podsCap := n.Status.Capacity[corev1.ResourcePods]
	cpuAlloc := n.Status.Allocatable[corev1.ResourceCPU]
	memAlloc := n.Status.Allocatable[corev1.ResourceMemory]

	d.Summary = append(d.Summary,
		detailKV{Label: "状态", Value: health.Text, Warn: health.Status != statusHealthy},
		detailKV{Label: "角色", Value: nodeRole(n.Labels)},
		detailKV{Label: "内部 IP", Value: nodeInternalIP(n)},
		detailKV{Label: "操作系统", Value: n.Status.NodeInfo.OSImage},
		detailKV{Label: "内核", Value: n.Status.NodeInfo.KernelVersion},
		detailKV{Label: "容器运行时", Value: n.Status.NodeInfo.ContainerRuntimeVersion},
		detailKV{Label: "Kubelet 版本", Value: n.Status.NodeInfo.KubeletVersion},
		detailKV{Label: "调度状态", Value: cordonText(n.Spec.Unschedulable), Warn: n.Spec.Unschedulable},
	)
	d.Spec = append(d.Spec,
		detailKV{Label: "CPU 容量", Value: cpuCap.String()},
		detailKV{Label: "CPU 可分配", Value: cpuAlloc.String()},
		detailKV{Label: "内存容量", Value: memCap.String()},
		detailKV{Label: "内存可分配", Value: memAlloc.String()},
		detailKV{Label: "Pod 上限", Value: podsCap.String()},
		detailKV{Label: "标签", Value: mapToSelectorString(n.Labels)},
	)
	if len(n.Spec.Taints) > 0 {
		taints := []string{}
		for _, t := range n.Spec.Taints {
			taints = append(taints, fmt.Sprintf("%s=%s:%s", t.Key, t.Value, t.Effect))
		}
		d.Spec = append(d.Spec, detailKV{Label: "污点", Value: strings.Join(taints, ", ")})
	}
	for _, c := range n.Status.Conditions {
		d.Conditions = append(d.Conditions, detailCondition{
			Type: string(c.Type), Status: string(c.Status), Reason: c.Reason, Message: c.Message,
		})
	}
	d.Events = fetchObjectEvents(ctx, cl, "", "Node", name)
	return nil
}

func cordonText(unschedulable bool) string {
	if unschedulable {
		return "已 cordon（不接收新 Pod）"
	}
	return "正常调度"
}

// ---------------- Service ----------------

func fillServiceDetail(ctx context.Context, cl *K8sClients, d *topologyDetail, ns, name string) error {
	svc, err := cl.Clientset.CoreV1().Services(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	// 后端端点
	pods, _ := cl.Clientset.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{})
	endpoints := 0
	for i := range pods.Items {
		p := &pods.Items[i]
		if p.Status.PodIP == "" || p.Status.Phase != corev1.PodRunning || !podConditionTrue(p, corev1.ContainersReady) {
			continue
		}
		if len(svc.Spec.Selector) > 0 && labelsMatch(svc.Spec.Selector, p.Labels) {
			endpoints++
		}
	}
	health := evalService(svc, endpoints)
	d.Status, d.StatusText, d.Reason, d.Badges = health.Status, health.Text, health.Reason, health.Badges
	d.Purpose = purposeFor("service", ns, name, svc.Labels)

	d.Summary = append(d.Summary,
		detailKV{Label: "类型", Value: string(svc.Spec.Type)},
		detailKV{Label: "ClusterIP", Value: svc.Spec.ClusterIP},
		detailKV{Label: "Selector", Value: mapToSelectorString(svc.Spec.Selector)},
		detailKV{Label: "后端端点", Value: fmt.Sprint(endpoints), Warn: endpoints == 0 && len(svc.Spec.Selector) > 0},
		detailKV{Label: "会话保持", Value: fmt.Sprint(svc.Spec.SessionAffinity)},
	)
	for _, p := range svc.Spec.Ports {
		target := ""
		if p.TargetPort.IntValue() > 0 {
			target = fmt.Sprint(p.TargetPort.IntValue())
		} else {
			target = p.TargetPort.StrVal
		}
		d.Spec = append(d.Spec, detailKV{
			Label: fmt.Sprintf("端口 %d", int(p.Port)),
			Value: fmt.Sprintf("%s → 容器端口 %s（协议 %s，NodePort %d）", p.Name, target, p.Protocol, int(p.NodePort)),
		})
	}
	if len(svc.Spec.ExternalIPs) > 0 {
		d.Summary = append(d.Summary, detailKV{Label: "外部 IP", Value: strings.Join(svc.Spec.ExternalIPs, ", ")})
	}
	d.Events = fetchObjectEvents(ctx, cl, ns, "Service", name)
	return nil
}

// ---------------- Ingress ----------------

func fillIngressDetail(ctx context.Context, cl *K8sClients, d *topologyDetail, ns, name string) error {
	ing, err := cl.Clientset.NetworkingV1().Ingresses(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	tlsMissing, certExpiring := []string{}, []string{}
	for _, t := range ing.Spec.TLS {
		sec, err := cl.Clientset.CoreV1().Secrets(ns).Get(ctx, t.SecretName, metav1.GetOptions{})
		if err != nil {
			tlsMissing = append(tlsMissing, t.SecretName)
			continue
		}
		if pem, ok := sec.Data["tls.crt"]; ok {
			if h := evalCert(pem); h.Status == statusCritical {
				tlsMissing = append(tlsMissing, t.SecretName+"（已过期）")
			} else if h.Status == statusWarning {
				certExpiring = append(certExpiring, t.SecretName)
			}
		}
	}
	health := evalIngress(ing, tlsMissing, certExpiring)
	d.Status, d.StatusText, d.Reason, d.Badges = health.Status, health.Text, health.Reason, health.Badges
	d.Purpose = purposeFor("ingress", ns, name, ing.Labels)

	cls := ""
	if ing.Spec.IngressClassName != nil {
		cls = *ing.Spec.IngressClassName
	}
	hosts := []string{}
	for _, r := range ing.Spec.Rules {
		if r.Host != "" {
			hosts = append(hosts, r.Host)
		}
	}
	d.Summary = append(d.Summary,
		detailKV{Label: "IngressClass", Value: cls, Warn: cls == ""},
		detailKV{Label: "域名", Value: strings.Join(hosts, ", ")},
		detailKV{Label: "TLS 证书", Value: strings.Join(ingTLSNames(ing), ", "), Warn: len(tlsMissing) > 0},
		detailKV{Label: "命名空间", Value: ns},
	)
	for _, r := range ing.Spec.Rules {
		if r.HTTP == nil {
			continue
		}
		for _, p := range r.HTTP.Paths {
			svcName := ""
			port := ""
			if p.Backend.Service != nil {
				svcName = p.Backend.Service.Name
				if p.Backend.Service.Port.Number > 0 {
					port = fmt.Sprint(p.Backend.Service.Port.Number)
				} else {
					port = p.Backend.Service.Port.Name
				}
			}
			host := r.Host
			if host == "" {
				host = "(默认)"
			}
			d.Spec = append(d.Spec, detailKV{
				Label: host + p.Path,
				Value: "→ Service " + svcName + ":" + port,
			})
		}
	}
	d.Events = fetchObjectEvents(ctx, cl, ns, "Ingress", name)
	return nil
}

func ingTLSNames(ing *networkingv1.Ingress) []string {
	out := []string{}
	for _, t := range ing.Spec.TLS {
		out = append(out, t.SecretName)
	}
	return out
}

// ---------------- PVC ----------------

func fillPVCDetail(ctx context.Context, cl *K8sClients, d *topologyDetail, ns, name string) error {
	pvc, err := cl.Clientset.CoreV1().PersistentVolumeClaims(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	health := evalPVC(string(pvc.Status.Phase))
	d.Status, d.StatusText, d.Reason, d.Badges = health.Status, health.Text, health.Reason, health.Badges
	d.Purpose = purposeFor("pvc", ns, name, pvc.Labels)

	size := pvc.Spec.Resources.Requests[corev1.ResourceStorage]
	modes := []string{}
	for _, m := range pvc.Spec.AccessModes {
		modes = append(modes, string(m))
	}
	pv := ""
	if pvc.Spec.VolumeName != "" {
		pv = pvc.Spec.VolumeName
	}
	volumeMode := ""
	if pvc.Spec.VolumeMode != nil {
		volumeMode = string(*pvc.Spec.VolumeMode)
	}
	d.Summary = append(d.Summary,
		detailKV{Label: "状态", Value: string(pvc.Status.Phase), Warn: health.Status != statusHealthy},
		detailKV{Label: "容量", Value: size.String()},
		detailKV{Label: "StorageClass", Value: storageClassName(pvc)},
		detailKV{Label: "访问模式", Value: strings.Join(modes, ", ")},
		detailKV{Label: "VolumeMode", Value: volumeMode},
		detailKV{Label: "绑定 PV", Value: pv},
		detailKV{Label: "命名空间", Value: ns},
	)
	d.Events = fetchObjectEvents(ctx, cl, ns, "PersistentVolumeClaim", name)
	return nil
}

// ---------------- ConfigMap / Secret ----------------

func fillConfigDetail(ctx context.Context, cl *K8sClients, d *topologyDetail, kind, ns, name string) error {
	if kind == "configmap" {
		cm, err := cl.Clientset.CoreV1().ConfigMaps(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		d.Purpose = purposeFor("configmap", ns, name, cm.Labels)
		d.Status, d.StatusText = statusHealthy, "已挂载"
		d.Summary = append(d.Summary,
			detailKV{Label: "类型", Value: "ConfigMap"},
			detailKV{Label: "数据项", Value: fmt.Sprint(len(cm.Data))},
			detailKV{Label: "命名空间", Value: ns},
			detailKV{Label: "创建时间", Value: cm.CreationTimestamp.Format("2006-01-02 15:04:05")},
		)
		for _, k := range sortedStringKeys(cm.Data) {
			d.Spec = append(d.Spec, detailKV{Label: "键 " + k, Value: fmt.Sprintf("%d 字节", len(cm.Data[k]))})
		}
		d.Events = fetchObjectEvents(ctx, cl, ns, "ConfigMap", name)
		return nil
	}
	sec, err := cl.Clientset.CoreV1().Secrets(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	isTLS := sec.Type == corev1.SecretTypeTLS
	health := healthInfo{Status: statusHealthy, Text: "已挂载"}
	if isTLS {
		d.Purpose = "TLS 证书（供 Ingress HTTPS 使用）：" + purposeFor("cert", ns, name, sec.Labels)
		if pem, ok := sec.Data["tls.crt"]; ok {
			health = evalCert(pem)
		}
	} else {
		d.Purpose = purposeFor("secret", ns, name, sec.Labels)
	}
	d.Status, d.StatusText, d.Reason, d.Badges = health.Status, health.Text, health.Reason, health.Badges
	d.Summary = append(d.Summary,
		detailKV{Label: "类型", Value: string(sec.Type)},
		detailKV{Label: "数据项", Value: fmt.Sprint(len(sec.Data))},
		detailKV{Label: "命名空间", Value: ns},
		detailKV{Label: "创建时间", Value: sec.CreationTimestamp.Format("2006-01-02 15:04:05")},
	)
	// Secret 只列键名，不泄露值
	for _, k := range sortedKeys(sec.Data) {
		d.Spec = append(d.Spec, detailKV{Label: "键 " + k, Value: fmt.Sprintf("%d 字节（内容已隐藏）", len(sec.Data[k]))})
	}
	d.Events = fetchObjectEvents(ctx, cl, ns, "Secret", name)
	return nil
}

// ---------------- StorageClass ----------------

func fillStorageClassDetail(ctx context.Context, cl *K8sClients, d *topologyDetail, name string) error {
	sc, err := cl.Clientset.StorageV1().StorageClasses().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	health := evalStorageClass(sc)
	d.Status, d.StatusText, d.Reason, d.Badges = health.Status, health.Text, health.Reason, health.Badges
	d.Purpose = purposeFor("storageclass", "", name, sc.Labels)

	reclaim := string(corev1.PersistentVolumeReclaimDelete)
	if sc.ReclaimPolicy != nil {
		reclaim = string(*sc.ReclaimPolicy)
	}
	binding := ""
	if sc.VolumeBindingMode != nil {
		binding = string(*sc.VolumeBindingMode)
	}
	d.Summary = append(d.Summary,
		detailKV{Label: "供应器", Value: sc.Provisioner},
		detailKV{Label: "回收策略", Value: reclaim, Warn: reclaim == string(corev1.PersistentVolumeReclaimDelete)},
		detailKV{Label: "默认类", Value: fmt.Sprint(sc.Annotations["storageclass.kubernetes.io/is-default-class"] == "true")},
		detailKV{Label: "绑定模式", Value: binding},
		detailKV{Label: "允许扩容", Value: fmt.Sprint(sc.AllowVolumeExpansion != nil && *sc.AllowVolumeExpansion)},
	)
	for k, v := range sc.Parameters {
		d.Spec = append(d.Spec, detailKV{Label: "参数 " + k, Value: v})
	}
	d.Events = fetchObjectEvents(ctx, cl, "", "StorageClass", name)
	return nil
}

// ---------------- 事件 ----------------

// fetchObjectEvents 拉取对象相关事件（按时间倒序，最多 30 条）
func fetchObjectEvents(ctx context.Context, cl *K8sClients, ns, kind, name string) []detailEvent {
	out := []detailEvent{}
	sel := "involvedObject.name=" + name
	if kind != "" {
		sel += ",involvedObject.kind=" + kind
	}
	var (
		list *corev1.EventList
		err  error
	)
	if ns == "" {
		list, err = cl.Clientset.CoreV1().Events("").List(ctx, metav1.ListOptions{FieldSelector: sel})
	} else {
		list, err = cl.Clientset.CoreV1().Events(ns).List(ctx, metav1.ListOptions{FieldSelector: sel})
	}
	if err != nil {
		return out
	}
	for i := range list.Items {
		e := &list.Items[i]
		last := e.LastTimestamp.Time
		if last.IsZero() && !e.EventTime.IsZero() {
			last = e.EventTime.Time
		}
		first := e.FirstTimestamp.Time
		out = append(out, detailEvent{
			Type: e.Type, Reason: e.Reason, Count: int(e.Count),
			Message: trimEventText(e.Message),
			First:   fmtTime(first), Last: fmtTime(last),
			Source: e.Source.Component,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Last > out[j].Last })
	if len(out) > 30 {
		out = out[:30]
	}
	return out
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02 15:04:05")
}

// ---------------- 关联关系 ----------------

// fillRelations 依据拓扑关系填充关联对象列表
func fillRelations(ctx context.Context, cl *K8sClients, d *topologyDetail, id, ns string) error {
	scope := ns
	if scope == "" {
		scope = "" // 集群级对象：全量
	}
	topo, err := buildTopology(ctx, cl, scope)
	if err != nil {
		return err
	}
	for _, e := range topo.Edges {
		if e.From == id {
			d.Relations = append(d.Relations, relationItem(e.Rel, "→", e.To))
		}
		if e.To == id {
			d.Relations = append(d.Relations, relationItem(e.Rel, "←", e.From))
		}
	}
	return nil
}

// relationItem 把拓扑边转成关联对象条目
func relationItem(rel, dir, id string) detailRelation {
	parts := strings.Split(id, "/")
	kind := parts[0]
	ns, name := "", ""
	if len(parts) == 2 {
		name = parts[1]
	} else if len(parts) >= 3 {
		ns = parts[1]
		name = strings.Join(parts[2:], "/")
	}
	return detailRelation{
		Rel:     relLabels[rel],
		Dir:     dir,
		Kind:    topoKindNames[kind],
		KindKey: kind,
		Ns:      ns,
		Name:    name,
	}
}

// ---------------- YAML ----------------

// topoObjectYAML 导出对象 YAML（去掉运行时字段，保留 status 便于排查）
func topoObjectYAML(ctx context.Context, cl *K8sClients, kind, ns, name string) string {
	var gvr schema.GroupVersionResource
	switch kind {
	case "node":
		gvr = schema.GroupVersionResource{Version: "v1", Resource: "nodes"}
	case "storageclass":
		gvr = schema.GroupVersionResource{Group: "storage.k8s.io", Version: "v1", Resource: "storageclasses"}
	default:
		def, ok := registry[topoGVRKind(kind)]
		if !ok {
			return ""
		}
		gvr = def.GVR
	}
	var (
		u   *unstructured.Unstructured
		err error
	)
	if gvr.Resource == "nodes" || gvr.Resource == "storageclasses" {
		u, err = cl.Dynamic.Resource(gvr).Get(ctx, name, metav1.GetOptions{})
	} else {
		u, err = cl.Dynamic.Resource(gvr).Namespace(ns).Get(ctx, name, metav1.GetOptions{})
	}
	if err != nil {
		return ""
	}
	if md, ok := u.Object["metadata"].(map[string]interface{}); ok {
		for _, k := range []string{"creationTimestamp", "resourceVersion", "uid", "generation", "managedFields", "selfLink"} {
			delete(md, k)
		}
	}
	data, _ := json.Marshal(u.Object)
	yb, _ := yaml.JSONToYAML(data)
	return string(yb)
}

// ---------------- 工具 ----------------

// imageTag 提取镜像 tag（无 tag 返回 latest）
func imageTag(image string) string {
	if i := strings.LastIndex(image, ":"); i > 0 && !strings.Contains(image[i:], "/") {
		return image[i+1:]
	}
	return "latest"
}

// quantityMap 把资源需求转成可读 map
func quantityMap(q corev1.ResourceList) map[string]string {
	out := map[string]string{}
	for k, v := range q {
		out[string(k)] = v.String()
	}
	return out
}

// quantityText 把资源 map 拼成一行文本
func quantityText(m map[string]string) string {
	keys := []string{}
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := []string{}
	for _, k := range keys {
		parts = append(parts, k+"="+m[k])
	}
	return strings.Join(parts, ", ")
}

// sortedKeys 返回排序后的 map key 列表
func sortedKeys(m map[string][]byte) []string {
	keys := []string{}
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// sortedStringKeys 返回排序后的字符串 map key 列表
func sortedStringKeys(m map[string]string) []string {
	keys := []string{}
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// kindNameForKind 拓扑 kind → K8s Kind 名
func kindNameForKind(kind string) string {
	switch kind {
	case "deployment":
		return "Deployment"
	case "statefulset":
		return "StatefulSet"
	case "daemonset":
		return "DaemonSet"
	}
	return kind
}

// 保留引用，避免未使用告警
var _ = resource.Quantity{}
var _ = appsv1.Deployment{}
var _ = storagev1.StorageClass{}
