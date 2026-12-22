package main

import (
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Column 定义资源表格的一列
type Column struct {
	Title string `json:"title"`
	Key   string `json:"key"`   // 从对象中提取值的路径，如 metadata.name / spec.replicas
	Width string `json:"width"` // 前端列宽（可选）
}

// ResourceDef 定义一种 K8s 资源的元数据
type ResourceDef struct {
	Kind       string                      `json:"kind"` // API 路径标识，如 deployments
	GVK        string                      `json:"gvk"`  // 展示用 group/version/kind
	Group      string                      `json:"-"`
	Version    string                      `json:"-"`
	Resource   string                      `json:"-"`
	KindName   string                      `json:"kindName"`   // 中文显示名
	Namespaced bool                        `json:"namespaced"` // 是否命名空间级
	GVR        schema.GroupVersionResource `json:"-"`
	Columns    []Column                    `json:"columns"`
	Category   string                      `json:"category"` // 前端分组：workload/network/config/storage
}

// registry 全部可管理资源定义
var registry = buildRegistry()

func gvr(group, version, resource string) schema.GroupVersionResource {
	return schema.GroupVersionResource{Group: group, Version: version, Resource: resource}
}

func buildRegistry() map[string]*ResourceDef {
	defs := []*ResourceDef{
		// ===== 工作负载 =====
		{
			Kind: "deployments", Group: "apps", Version: "v1", Resource: "deployments",
			KindName: "Deployment 部署", Namespaced: true, Category: "workload",
			GVR: gvr("apps", "v1", "deployments"), GVK: "apps/v1 Deployment",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"},
				{Title: "命名空间", Key: "metadata.namespace"},
				{Title: "副本", Key: "status.replicas"},
				{Title: "就绪", Key: "status.readyReplicas"},
				{Title: "可用", Key: "status.availableReplicas"},
				{Title: "镜像", Key: "spec.template.spec.containers[0].image"},
				{Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		{
			Kind: "statefulsets", Group: "apps", Version: "v1", Resource: "statefulsets",
			KindName: "StatefulSet 有状态集", Namespaced: true, Category: "workload",
			GVR: gvr("apps", "v1", "statefulsets"), GVK: "apps/v1 StatefulSet",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"},
				{Title: "命名空间", Key: "metadata.namespace"},
				{Title: "副本", Key: "status.replicas"},
				{Title: "就绪", Key: "status.readyReplicas"},
				{Title: "镜像", Key: "spec.template.spec.containers[0].image"},
				{Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		{
			Kind: "daemonsets", Group: "apps", Version: "v1", Resource: "daemonsets",
			KindName: "DaemonSet 守护集", Namespaced: true, Category: "workload",
			GVR: gvr("apps", "v1", "daemonsets"), GVK: "apps/v1 DaemonSet",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"},
				{Title: "命名空间", Key: "metadata.namespace"},
				{Title: "期望", Key: "status.desiredNumberScheduled"},
				{Title: "就绪", Key: "status.numberReady"},
				{Title: "镜像", Key: "spec.template.spec.containers[0].image"},
				{Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		{
			Kind: "replicasets", Group: "apps", Version: "v1", Resource: "replicasets",
			KindName: "ReplicaSet 副本集", Namespaced: true, Category: "workload",
			GVR: gvr("apps", "v1", "replicasets"), GVK: "apps/v1 ReplicaSet",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"}, {Title: "命名空间", Key: "metadata.namespace"},
				{Title: "副本", Key: "status.replicas"}, {Title: "就绪", Key: "status.readyReplicas"},
				{Title: "镜像", Key: "spec.template.spec.containers[0].image"},
				{Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		{
			Kind: "pods", Group: "", Version: "v1", Resource: "pods",
			KindName: "Pod 容器组", Namespaced: true, Category: "workload",
			GVR: gvr("", "v1", "pods"), GVK: "v1 Pod",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"}, {Title: "命名空间", Key: "metadata.namespace"},
				{Title: "状态", Key: "status.phase"}, {Title: "节点", Key: "spec.nodeName"},
				{Title: "Pod IP", Key: "status.podIP"},
				{Title: "重启次数", Key: "status.containerStatuses[0].restartCount"},
				{Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		{
			Kind: "jobs", Group: "batch", Version: "v1", Resource: "jobs",
			KindName: "Job 任务", Namespaced: true, Category: "workload",
			GVR: gvr("batch", "v1", "jobs"), GVK: "batch/v1 Job",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"}, {Title: "命名空间", Key: "metadata.namespace"},
				{Title: "完成", Key: "status.succeeded"}, {Title: "失败", Key: "status.failed"},
				{Title: "镜像", Key: "spec.template.spec.containers[0].image"},
				{Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		{
			Kind: "cronjobs", Group: "batch", Version: "v1", Resource: "cronjobs",
			KindName: "CronJob 定时任务", Namespaced: true, Category: "workload",
			GVR: gvr("batch", "v1", "cronjobs"), GVK: "batch/v1 CronJob",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"}, {Title: "命名空间", Key: "metadata.namespace"},
				{Title: "调度", Key: "spec.schedule"}, {Title: "暂停", Key: "spec.suspend"},
				{Title: "镜像", Key: "spec.jobTemplate.spec.template.spec.containers[0].image"},
				{Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		// ===== 网络 =====
		{
			Kind: "services", Group: "", Version: "v1", Resource: "services",
			KindName: "Service 服务", Namespaced: true, Category: "network",
			GVR: gvr("", "v1", "services"), GVK: "v1 Service",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"}, {Title: "命名空间", Key: "metadata.namespace"},
				{Title: "类型", Key: "spec.type"}, {Title: "Cluster IP", Key: "spec.clusterIP"},
				{Title: "端口", Key: "spec.ports[0].port"}, {Title: "Selector", Key: "spec.selector"},
				{Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		{
			Kind: "ingresses", Group: "networking.k8s.io", Version: "v1", Resource: "ingresses",
			KindName: "Ingress 路由", Namespaced: true, Category: "network",
			GVR: gvr("networking.k8s.io", "v1", "ingresses"), GVK: "networking.k8s.io/v1 Ingress",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"}, {Title: "命名空间", Key: "metadata.namespace"},
				{Title: "Host", Key: "spec.rules[0].host"}, {Title: "Class", Key: "spec.ingressClassName"},
				{Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		// ===== 配置 =====
		{
			Kind: "configmaps", Group: "", Version: "v1", Resource: "configmaps",
			KindName: "ConfigMap 配置", Namespaced: true, Category: "config",
			GVR: gvr("", "v1", "configmaps"), GVK: "v1 ConfigMap",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"}, {Title: "命名空间", Key: "metadata.namespace"},
				{Title: "键数", Key: "data"}, {Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		{
			Kind: "secrets", Group: "", Version: "v1", Resource: "secrets",
			KindName: "Secret 密钥", Namespaced: true, Category: "config",
			GVR: gvr("", "v1", "secrets"), GVK: "v1 Secret",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"}, {Title: "命名空间", Key: "metadata.namespace"},
				{Title: "类型", Key: "type"}, {Title: "键数", Key: "data"},
				{Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		{
			Kind: "namespaces", Group: "", Version: "v1", Resource: "namespaces",
			KindName: "Namespace 命名空间", Namespaced: false, Category: "config",
			GVR: gvr("", "v1", "namespaces"), GVK: "v1 Namespace",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"}, {Title: "状态", Key: "status.phase"},
				{Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		// ===== 存储 =====
		{
			Kind: "persistentvolumeclaims", Group: "", Version: "v1", Resource: "persistentvolumeclaims",
			KindName: "PVC 存储声明", Namespaced: true, Category: "storage",
			GVR: gvr("", "v1", "persistentvolumeclaims"), GVK: "v1 PersistentVolumeClaim",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"}, {Title: "命名空间", Key: "metadata.namespace"},
				{Title: "状态", Key: "status.phase"}, {Title: "容量", Key: "spec.resources.requests.storage"},
				{Title: "存储类", Key: "spec.storageClassName"}, {Title: "卷", Key: "spec.volumeName"},
				{Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		{
			Kind: "persistentvolumes", Group: "", Version: "v1", Resource: "persistentvolumes",
			KindName: "PV 存储卷", Namespaced: false, Category: "storage",
			GVR: gvr("", "v1", "persistentvolumes"), GVK: "v1 PersistentVolume",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"}, {Title: "状态", Key: "status.phase"},
				{Title: "容量", Key: "spec.capacity.storage"}, {Title: "回收策略", Key: "spec.persistentVolumeReclaimPolicy"},
				{Title: "访问模式", Key: "spec.accessModes[0]"}, {Title: "存储类", Key: "spec.storageClassName"},
				{Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		{
			Kind: "storageclasses", Group: "storage.k8s.io", Version: "v1", Resource: "storageclasses",
			KindName: "StorageClass 存储类", Namespaced: false, Category: "storage",
			GVR: gvr("storage.k8s.io", "v1", "storageclasses"), GVK: "storage.k8s.io/v1 StorageClass",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"}, {Title: "Provisioner", Key: "provisioner"},
				{Title: "回收策略", Key: "reclaimPolicy"}, {Title: "默认", Key: "metadata.annotations[storageclass.kubernetes.io/is-default-class]"},
				{Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		// ===== 安全与治理（对照企业级平台补齐的高频资源）=====
		{
			Kind: "networkpolicies", Group: "networking.k8s.io", Version: "v1", Resource: "networkpolicies",
			KindName: "网络策略 NetworkPolicy", Namespaced: true, Category: "security",
			GVR: gvr("networking.k8s.io", "v1", "networkpolicies"), GVK: "networking.k8s.io/v1 NetworkPolicy",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"}, {Title: "命名空间", Key: "metadata.namespace"},
				{Title: "Pod 选择器", Key: "spec.podSelector"}, {Title: "策略类型", Key: "spec.policyTypes[0]"},
				{Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		{
			Kind: "horizontalpodautoscalers", Group: "autoscaling", Version: "v2", Resource: "horizontalpodautoscalers",
			KindName: "弹性伸缩 HPA", Namespaced: true, Category: "governance",
			GVR: gvr("autoscaling", "v2", "horizontalpodautoscalers"), GVK: "autoscaling/v2 HorizontalPodAutoscaler",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"}, {Title: "命名空间", Key: "metadata.namespace"},
				{Title: "目标", Key: "spec.scaleTargetRef.name"}, {Title: "最小副本", Key: "spec.minReplicas"},
				{Title: "最大副本", Key: "spec.maxReplicas"}, {Title: "当前副本", Key: "status.currentReplicas"},
				{Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		{
			Kind: "poddisruptionbudgets", Group: "policy", Version: "v1", Resource: "poddisruptionbudgets",
			KindName: "中断预算 PDB", Namespaced: true, Category: "governance",
			GVR: gvr("policy", "v1", "poddisruptionbudgets"), GVK: "policy/v1 PodDisruptionBudget",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"}, {Title: "命名空间", Key: "metadata.namespace"},
				{Title: "最小可用", Key: "spec.minAvailable"}, {Title: "最大不可用", Key: "spec.maxUnavailable"},
				{Title: "当前健康", Key: "status.currentHealthy"}, {Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		{
			Kind: "resourcequotas", Group: "", Version: "v1", Resource: "resourcequotas",
			KindName: "资源配额 ResourceQuota", Namespaced: true, Category: "governance",
			GVR: gvr("", "v1", "resourcequotas"), GVK: "v1 ResourceQuota",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"}, {Title: "命名空间", Key: "metadata.namespace"},
				{Title: "CPU 限制", Key: "spec.hard.requests.cpu"}, {Title: "内存限制", Key: "spec.hard.requests.memory"},
				{Title: "Pod 上限", Key: "spec.hard.pods"}, {Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		{
			Kind: "limitranges", Group: "", Version: "v1", Resource: "limitranges",
			KindName: "限制范围 LimitRange", Namespaced: true, Category: "governance",
			GVR: gvr("", "v1", "limitranges"), GVK: "v1 LimitRange",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"}, {Title: "命名空间", Key: "metadata.namespace"},
				{Title: "限制项", Key: "spec.limits[0].type"}, {Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		{
			Kind: "priorityclasses", Group: "scheduling.k8s.io", Version: "v1", Resource: "priorityclasses",
			KindName: "优先级 PriorityClass", Namespaced: false, Category: "governance",
			GVR: gvr("scheduling.k8s.io", "v1", "priorityclasses"), GVK: "scheduling.k8s.io/v1 PriorityClass",
			Columns: []Column{
				{Title: "名称", Key: "metadata.name"}, {Title: "优先级", Key: "value"},
				{Title: "全局默认", Key: "globalDefault"}, {Title: "抢占策略", Key: "preemptionPolicy"},
				{Title: "创建时间", Key: "metadata.creationTimestamp"},
			},
		},
		// ===== 事件 =====
		{
			Kind: "events", Group: "", Version: "v1", Resource: "events",
			KindName: "Event 事件", Namespaced: true, Category: "other",
			GVR: gvr("", "v1", "events"), GVK: "v1 Event",
			Columns: []Column{
				{Title: "类型", Key: "type"}, {Title: "原因", Key: "reason"},
				{Title: "对象", Key: "involvedObject.name"}, {Title: "命名空间", Key: "metadata.namespace"},
				{Title: "消息", Key: "message"}, {Title: "次数", Key: "count"},
				{Title: "最后时间", Key: "lastTimestamp"},
			},
		},
	}

	m := make(map[string]*ResourceDef, len(defs))
	for _, d := range defs {
		m[d.Kind] = d
	}
	return m
}
