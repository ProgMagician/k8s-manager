package main

// aiops_playbook.go —— AIOps 自动剧本 + 知识沉淀
//
// 自动剧本：把「检测 → 分析 → 决策 → 执行 → 验证」固化成可一键执行的运维剧本。
//   · 低危剧本（重启异常 Pod、扩容 OOM 工作负载、cordon 异常节点）可直接执行
//   · 中高危剧本（清理备份、滚动重启）必须人工确认（confirm=true）
//   · 执行完给出验证步骤，结果回显
//
// 知识沉淀：内置排障知识库（可持久化扩展）+ ChatOps 问答（规则检索 + 实时集群事实）。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// playbookDef 剧本定义
type playbookDef struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Category    string   `json:"category"` // 故障自愈 | 容量治理 | 稳定性
	Risk        string   `json:"risk"`     // low | medium | high
	Desc        string   `json:"desc"`
	Trigger     string   `json:"trigger"` // 命中条件说明
	Action      string   `json:"action"`  // 内部动作标识
	Steps       []string `json:"steps"`
	Verify      []string `json:"verify"`
	NeedConfirm bool     `json:"needConfirm"` // 中高危必须人工确认
	Matched     bool     `json:"matched"`     // 当前是否命中
	Target      string   `json:"target,omitempty"`
	Detail      string   `json:"detail,omitempty"`
}

// playbookRunResult 剧本执行结果
type playbookRunResult struct {
	Playbook string            `json:"playbook"`
	Success  bool              `json:"success"`
	Message  string            `json:"message"`
	Steps    []string          `json:"steps"`
	Verify   []string          `json:"verify"`
	Executed map[string]string `json:"executed"`
}

// aiopsPlaybooksHandler GET /api/aiops/playbooks
// 列出所有剧本，并标注当前是否命中条件
func aiopsPlaybooksHandler(c *gin.Context) {
	pbs := builtinPlaybooks()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl, err := getClients()
	if err == nil {
		for i := range pbs {
			evaluatePlaybook(ctx, cl, &pbs[i])
		}
	}
	// 命中的排前面
	sort.SliceStable(pbs, func(i, j int) bool { return pbs[i].Matched && !pbs[j].Matched })
	c.JSON(http.StatusOK, gin.H{"playbooks": pbs, "total": len(pbs)})
}

// builtinPlaybooks 内置剧本清单
func builtinPlaybooks() []playbookDef {
	return []playbookDef{
		{
			ID: "restart-crashloop-pod", Name: "重启 CrashLoop 的 Pod", Category: "故障自愈", Risk: "low",
			Desc:        "删除处于 CrashLoopBackOff 的 Pod，由工作负载控制器重建一个干净实例",
			Trigger:     "容器处于 CrashLoopBackOff / RunContainerError 且持续 5 分钟以上",
			Action:      "restart-pod",
			NeedConfirm: false,
			Steps:       []string{"确认 Pod 处于 CrashLoopBackOff", "删除该 Pod（不删除工作负载）", "等待控制器重建 Pod"},
			Verify:      []string{"新 Pod 状态变为 Running", "容器重启次数归零"},
		},
		{
			ID: "scale-oom-deployment", Name: "扩容 OOM 的工作负载", Category: "容量治理", Risk: "low",
			Desc:        "对出现 OOMKilled 的 Deployment 副本数 +1，缓解单实例内存不足",
			Trigger:     "Deployment 的 Pod 出现 OOMKilled 终止原因",
			Action:      "scale-deployment",
			NeedConfirm: false,
			Steps:       []string{"定位 OOMKilled 的 Deployment", "副本数 +1", "观察新的 Pod 是否就绪"},
			Verify:      []string{"readyReplicas 增加", "新 Pod 无 OOMKilled"},
		},
		{
			ID: "cordon-notready-node", Name: "隔离 NotReady 节点", Category: "故障自愈", Risk: "low",
			Desc:        "把 NotReady 的节点标记为不可调度，避免新 Pod 继续调度上去",
			Trigger:     "节点 Ready=False 持续 10 分钟以上",
			Action:      "cordon-node",
			NeedConfirm: false,
			Steps:       []string{"确认节点 Ready=False", "执行 cordon", "检查该节点上的 Pod 状态"},
			Verify:      []string{"节点 spec.unschedulable=true"},
		},
		{
			ID: "restart-failed-target", Name: "重建采集失败的监控目标", Category: "稳定性", Risk: "low",
			Desc:        "重建 TargetDown 的 exporter Pod，恢复 Prometheus 采集",
			Trigger:     "Prometheus 出现 TargetDown 且目标 Pod 非 Running",
			Action:      "restart-pod",
			NeedConfirm: false,
			Steps:       []string{"定位 TargetDown 对应的 exporter Pod", "删除该 Pod", "等待 Prometheus 重新抓取"},
			Verify:      []string{"Prometheus target 恢复 up"},
		},
		{
			ID: "cleanup-old-backups", Name: "清理超期的集群备份", Category: "稳定性", Risk: "medium",
			Desc:        "按保留策略删除超期的 etcd 快照与证书配置包，释放磁盘空间",
			Trigger:     "存在超出「保留份数 + 保留天数」策略的备份",
			Action:      "cleanup-backups",
			NeedConfirm: true,
			Steps:       []string{"预览将被删除的备份清单", "确认后删除", "核对磁盘占用"},
			Verify:      []string{"备份目录占用下降", "保留份数不少于策略值"},
		},
		{
			ID: "restart-workload-rollout", Name: "滚动重启可疑工作负载", Category: "故障自愈", Risk: "high",
			Desc:        "对可疑的工作负载执行一次滚动重启（会短暂影响服务，必须人工确认）",
			Trigger:     "人工判断疑似配置或内存态问题，需要重置进程环境",
			Action:      "restart-workload",
			NeedConfirm: true,
			Steps:       []string{"确认影响面与回滚方案", "触发滚动重启", "观察 rollout 进度"},
			Verify:      []string{"工作负载副本全部就绪"},
		},
	}
}

// evaluatePlaybook 评估剧本是否命中当前集群状态
func evaluatePlaybook(ctx context.Context, cl *K8sClients, pb *playbookDef) {
	switch pb.Action {
	case "restart-pod":
		pods, err := cl.Clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
		if err != nil {
			return
		}
		for i := range pods.Items {
			p := &pods.Items[i]
			for _, cs := range p.Status.ContainerStatuses {
				if cs.State.Waiting == nil {
					continue
				}
				switch cs.State.Waiting.Reason {
				case "CrashLoopBackOff", "RunContainerError", "CreateContainerError":
					pb.Matched = true
					pb.Target = p.Namespace + "/" + p.Name
					pb.Detail = "容器 " + cs.Name + " 处于 " + cs.State.Waiting.Reason
					return
				}
			}
		}
	case "scale-deployment":
		pods, err := cl.Clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
		if err != nil {
			return
		}
		seen := map[string]bool{}
		for i := range pods.Items {
			p := &pods.Items[i]
			for _, cs := range p.Status.ContainerStatuses {
				t := cs.LastTerminationState.Terminated
				if t == nil || t.Reason != "OOMKilled" {
					continue
				}
				dep := ""
				for _, or := range p.OwnerReferences {
					if or.Kind == "ReplicaSet" {
						dep = or.Name
					}
				}
				key := p.Namespace + "/" + dep
				if dep != "" && !seen[key] {
					seen[key] = true
					pb.Matched = true
					pb.Target = key
					pb.Detail = "Pod " + p.Name + " 曾被 OOMKilled"
					return
				}
			}
		}
	case "cordon-node":
		nodes, err := cl.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
		if err != nil {
			return
		}
		for i := range nodes.Items {
			n := &nodes.Items[i]
			for _, cond := range n.Status.Conditions {
				if cond.Type == corev1.NodeReady && cond.Status != corev1.ConditionTrue {
					pb.Matched = true
					pb.Target = n.Name
					pb.Detail = "节点 Ready=False：" + cond.Message
					return
				}
			}
		}
	case "cleanup-backups":
		r := loadRetention()
		items := listBackupFiles()
		_, _, expired := applyRetention(items, r)
		if len(expired) > 0 {
			pb.Matched = true
			pb.Target = fmt.Sprintf("%d 份", len(expired))
			pb.Detail = fmt.Sprintf("将清理 %d 份备份，释放 %s", len(expired), humanSize(sumBytes(expired)))
		}
	case "restart-workload":
		pb.Matched = false
	}
}

// aiopsPlaybookRunHandler POST /api/aiops/playbooks/:id/run
// body: {"confirm": true}（中高危剧本必须 confirm=true）
func aiopsPlaybookRunHandler(c *gin.Context) {
	id := c.Param("id")
	var req struct {
		Confirm bool   `json:"confirm"`
		Target  string `json:"target"`
	}
	c.ShouldBindJSON(&req)

	pbs := builtinPlaybooks()
	var pb *playbookDef
	for i := range pbs {
		if pbs[i].ID == id {
			pb = &pbs[i]
			break
		}
	}
	if pb == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "剧本不存在: " + id})
		return
	}
	if pb.NeedConfirm && !req.Confirm {
		c.JSON(http.StatusConflict, gin.H{
			"error":       "该剧本风险等级为 " + pb.Risk + "，需要人工确认后再执行",
			"needConfirm": true, "playbook": pb,
		})
		return
	}

	cl, err := getClients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	res := playbookRunResult{Playbook: pb.Name, Executed: map[string]string{}, Steps: pb.Steps, Verify: pb.Verify}
	target := req.Target
	if target == "" {
		evaluatePlaybook(ctx, cl, pb)
		target = pb.Target
	}
	if target == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "没有可操作的目标，请先确认剧本是否命中"})
		return
	}

	switch pb.Action {
	case "restart-pod":
		parts := strings.SplitN(target, "/", 2)
		if len(parts) != 2 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "目标格式应为 命名空间/Pod名"})
			return
		}
		err = cl.Clientset.CoreV1().Pods(parts[0]).Delete(ctx, parts[1], metav1.DeleteOptions{})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "删除 Pod 失败: " + err.Error()})
			return
		}
		res.Executed["删除 Pod"] = target
		res.Message = "已删除 Pod " + target + "，控制器将重建"
		res.Verify = append(res.Verify, "等待 30 秒后确认新 Pod 状态为 Running")

	case "scale-deployment":
		parts := strings.SplitN(target, "/", 2)
		if len(parts) != 2 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "目标格式应为 命名空间/Deployment名"})
			return
		}
		depName := parts[1]
		rss, _ := cl.Clientset.AppsV1().ReplicaSets(parts[0]).List(ctx, metav1.ListOptions{})
		for _, rs := range rss.Items {
			for _, or := range rs.OwnerReferences {
				if or.Kind == "Deployment" {
					depName = or.Name
				}
			}
		}
		dep, err := cl.Clientset.AppsV1().Deployments(parts[0]).Get(ctx, depName, metav1.GetOptions{})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "读取 Deployment 失败: " + err.Error()})
			return
		}
		cur := int32(1)
		if dep.Spec.Replicas != nil {
			cur = *dep.Spec.Replicas
		}
		_, err = cl.Clientset.AppsV1().Deployments(parts[0]).UpdateScale(ctx, depName, newScale(cur+1), metav1.UpdateOptions{})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "扩缩容失败: " + err.Error()})
			return
		}
		res.Executed["副本数"] = fmt.Sprintf("%d → %d", cur, cur+1)
		res.Message = fmt.Sprintf("Deployment %s/%s 副本数 %d → %d", parts[0], depName, cur, cur+1)

	case "cordon-node":
		node, err := cl.Clientset.CoreV1().Nodes().Get(ctx, target, metav1.GetOptions{})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "读取节点失败: " + err.Error()})
			return
		}
		node.Spec.Unschedulable = true
		_, err = cl.Clientset.CoreV1().Nodes().Update(ctx, node, metav1.UpdateOptions{})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "cordon 失败: " + err.Error()})
			return
		}
		res.Executed["cordon"] = target
		res.Message = "节点 " + target + " 已标记为不可调度"

	case "cleanup-backups":
		r := loadRetention()
		deleted, failed, freed := runCleanup(r)
		res.Executed["删除备份"] = fmt.Sprintf("%d 份，释放 %s", len(deleted), humanSize(freed))
		res.Message = fmt.Sprintf("已清理 %d 份备份，释放 %s", len(deleted), humanSize(freed))
		if len(failed) > 0 {
			res.Success = false
			res.Message += fmt.Sprintf("（%d 项失败）", len(failed))
		}

	case "restart-workload":
		parts := strings.SplitN(target, "/", 2)
		if len(parts) != 2 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "目标格式应为 命名空间/工作负载名"})
			return
		}
		dep, err := cl.Clientset.AppsV1().Deployments(parts[0]).Get(ctx, parts[1], metav1.GetOptions{})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "读取 Deployment 失败: " + err.Error()})
			return
		}
		ann := dep.Spec.Template.Annotations
		if ann == nil {
			ann = map[string]string{}
		}
		ann["k8s-manager/restartedAt"] = time.Now().Format(time.RFC3339)
		dep.Spec.Template.Annotations = ann
		_, err = cl.Clientset.AppsV1().Deployments(parts[0]).Update(ctx, dep, metav1.UpdateOptions{})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "滚动重启失败: " + err.Error()})
			return
		}
		res.Executed["滚动重启"] = target
		res.Message = "已触发 " + target + " 的滚动重启"
	}

	res.Success = true
	c.JSON(http.StatusOK, res)
}

// newScale 构造一个 Scale 对象（副本数）
func newScale(replicas int32) *autoscalingv1.Scale {
	return &autoscalingv1.Scale{ObjectMeta: metav1.ObjectMeta{}, Spec: autoscalingv1.ScaleSpec{Replicas: replicas}}
}

// ---------------- 知识库 + ChatOps ----------------

// knowledgeItem 一条知识条目
type knowledgeItem struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Symptom  string   `json:"symptom"`
	Steps    []string `json:"steps"`
	Tags     []string `json:"tags"`
	Playbook string   `json:"playbook,omitempty"`
	Source   string   `json:"source"`
	Custom   bool     `json:"custom"`
}

// knowledgeStore 知识库文件（用户自定义条目持久化）
type knowledgeStore struct {
	Items []knowledgeItem `json:"items"`
}

var knowledgePaths = []string{"/opt/k8s-manager/aiops-knowledge.json", "./aiops-knowledge.json"}

// knowledgeFilePath 返回可写的知识库文件路径
func knowledgeFilePath() string {
	for _, p := range knowledgePaths {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	for _, p := range knowledgePaths {
		dir := filepath.Dir(p)
		if dir == "." {
			return p
		}
		if err := os.MkdirAll(dir, 0755); err == nil {
			return p
		}
	}
	return ""
}

// loadCustomKnowledge 读取用户自定义知识条目
func loadCustomKnowledge() []knowledgeItem {
	out := []knowledgeItem{}
	p := knowledgeFilePath()
	if p == "" {
		return out
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return out
	}
	var store knowledgeStore
	if err := json.Unmarshal(data, &store); err != nil {
		return out
	}
	for _, it := range store.Items {
		it.Custom = true
		out = append(out, it)
	}
	return out
}

// saveCustomKnowledge 保存用户自定义知识条目
func saveCustomKnowledge(items []knowledgeItem) error {
	p := knowledgeFilePath()
	if p == "" {
		return fmt.Errorf("没有可写的知识库文件路径")
	}
	data, _ := json.MarshalIndent(knowledgeStore{Items: items}, "", "  ")
	return os.WriteFile(p, data, 0644)
}

// builtinKnowledge 内置知识库
func builtinKnowledge() []knowledgeItem {
	return []knowledgeItem{
		{
			ID: "pod-crashloop", Title: "Pod CrashLoopBackOff 排查", Source: "内置",
			Symptom:  "容器反复重启，describe 显示 Back-off restarting failed container",
			Steps:    []string{"kubectl logs <pod> --previous 看上一次退出的日志", "kubectl describe pod 看 Events 里的探针失败或配置错误", "检查 liveness/readiness 探针配置是否与实际启动时间匹配", "确认依赖（数据库/配置中心）是否可达，避免启动期探针误杀", "修复后由控制器重建，仍不行再考虑回滚镜像"},
			Tags:     []string{"pod", "crashloop", "重启", "探针"},
			Playbook: "restart-crashloop-pod",
		},
		{
			ID: "pod-oom", Title: "Pod OOMKilled 排查", Source: "内置",
			Symptom:  "容器退出码 137，reason 为 OOMKilled",
			Steps:    []string{"确认 limit 是否过小：describe pod 看 Limits", "看内存用量曲线判断是内存泄漏还是配置偏小", "优先调大 memory limit 或让 limit 约为 request 的 1.5 到 2 倍", "内存型业务注意 JVM 堆上限参数，避免与容器 limit 冲突", "必要时先扩容副本降低单实例压力"},
			Tags:     []string{"pod", "oom", "内存", "137"},
			Playbook: "scale-oom-deployment",
		},
		{
			ID: "node-notready", Title: "节点 NotReady 排查", Source: "内置",
			Symptom:  "get nodes 显示 NotReady，节点上的 Pod 状态异常",
			Steps:    []string{"SSH 到该节点执行 systemctl status kubelet 与 journalctl 查看日志", "检查磁盘是否写满，磁盘满会直接导致 kubelet 停止上报", "检查容器运行时：crictl info 与 systemctl status containerd", "检查网络与时间同步，时钟漂移也会导致 NotReady", "恢复后执行 uncordon 让节点重新参与调度"},
			Tags:     []string{"node", "notready", "kubelet", "磁盘"},
			Playbook: "cordon-notready-node",
		},
		{
			ID: "disk-high", Title: "节点磁盘使用率高排查", Source: "内置",
			Symptom: "NodeDiskUsageHigh 告警，磁盘使用率超过 85%",
			Steps:   []string{"df -h 看是哪个挂载点占用高（一般是 containerd 或 kubelet 目录）", "du -sh 逐层定位大目录", "crictl images 列出镜像并清理无用镜像", "journalctl --vacuum-size 清理日志", "确认磁盘增长趋势，必要时扩容云盘或调整镜像 GC 策略"},
			Tags:    []string{"磁盘", "disk", "容量", "清理"},
		},
		{
			ID: "memory-high", Title: "节点内存使用率高排查", Source: "内置",
			Symptom: "NodeMemoryUsageHigh 告警，内存使用率超过 90%",
			Steps:   []string{"top 与 free -h 判断是进程占用还是缓存", "按 Pod 聚合内存用量，定位到具体工作负载", "检查是否有缓存型进程需要调大 limit 或限制内存", "确认内核参数与 swap 设置，避免 OOM 杀进程"},
			Tags:    []string{"内存", "memory", "容量"},
		},
		{
			ID: "service-no-endpoints", Title: "Service 无后端端点排查", Source: "内置",
			Symptom: "Service 访问 503 或 Connection refused",
			Steps:   []string{"get endpoints 看是否为空", "核对 selector 与 Pod labels 是否完全匹配", "确认后端 Pod 是否就绪，探针失败会导致不进入 Endpoints", "确认端口号与 targetPort 一致", "检查 NetworkPolicy 是否拦截"},
			Tags:    []string{"service", "endpoints", "503", "网络"},
		},
		{
			ID: "tls-expiry", Title: "TLS 证书过期排查", Source: "内置",
			Symptom: "Ingress 报 x509 certificate has expired",
			Steps:   []string{"get secret 取出 tls.crt 后用 openssl x509 -noout -dates 查看有效期", "用平台「服务拓扑」查看证书到期时间，过期会标红", "生成新证书并更新 Secret，type 必须保持 kubernetes.io/tls", "重新添加 Ingress 的 tls 引用可触发热加载"},
			Tags:    []string{"tls", "证书", "ingress", "过期"},
		},
		{
			ID: "pvc-pending", Title: "PVC Pending 排查", Source: "内置",
			Symptom: "PVC 长时间 Pending，Pod 卡在 ContainerCreating",
			Steps:   []string{"describe pvc 看 Events，通常是 StorageClass 无供应器或容量不足", "get sc 确认 StorageClass 存在且 provisioner 正常", "检查是否有多套存储插件冲突", "确认节点亲和与拓扑是否与 StorageClass 的 allowedTopologies 匹配"},
			Tags:    []string{"pvc", "storage", "pending", "存储"},
		},
		{
			ID: "alert-storm", Title: "告警风暴收敛", Source: "内置",
			Symptom: "同一时间出现大量相似告警，人工无法判断哪条是真问题",
			Steps:   []string{"在 AIOps「告警降噪」页看聚类结果，同 alertname 会合并成簇", "看动态基线，持续时长显著高于过去 7 天均值的是新问题", "衍生告警通常是主告警的连带反应，先处理主告警", "对已知噪声用 Alertmanager 静默，而不是改阈值", "阈值应该用动态基线而不是固定值，避免业务波动误报"},
			Tags:    []string{"告警", "降噪", "alertmanager", "基线"},
		},
		{
			ID: "backup-rollback", Title: "集群升级前备份与回滚", Source: "内置",
			Symptom: "准备做控制面或组件升级，需要先备份并规划回滚",
			Steps:   []string{"在「集群升级助手」页执行备份，包含 etcd 快照与证书配置打包", "设置保留策略，保留最近 N 份或 N 天，避免磁盘被旧备份占满", "记录备份文件名与时间点，作为回滚锚点", "升级后先跑验证清单：get nodes、kube-system Pod、apiservice", "异常时按回滚方案逐项恢复，并重新校验 etcd 数据一致性"},
			Tags:    []string{"备份", "升级", "回滚", "etcd"},
		},
	}
}

// aiopsKnowledgeHandler GET/POST /api/aiops/knowledge
func aiopsKnowledgeHandler(c *gin.Context) {
	if c.Request.Method == http.MethodPost {
		var req knowledgeItem
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误: " + err.Error()})
			return
		}
		if req.Title == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "标题必填"})
			return
		}
		if req.ID == "" {
			req.ID = fmt.Sprintf("custom-%d", time.Now().Unix())
		}
		req.Source = "自定义"
		req.Custom = true
		items := loadCustomKnowledge()
		items = append(items, req)
		if err := saveCustomKnowledge(items); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "id": req.ID})
		return
	}
	items := append(builtinKnowledge(), loadCustomKnowledge()...)
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items)})
}

// aiopsAskHandler POST /api/aiops/ask
// ChatOps 问答：先识别意图并给出实时事实，否则回落到知识库检索
func aiopsAskHandler(c *gin.Context) {
	var req struct {
		Question string `json:"question"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Question) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "question 必填"})
		return
	}
	q := strings.ToLower(req.Question)
	answer := ""
	refs := []knowledgeItem{}
	actions := []*timelineRef{}

	switch {
	case strings.Contains(q, "备份") && (strings.Contains(q, "清理") || strings.Contains(q, "空间") || strings.Contains(q, "占用")):
		r := loadRetention()
		items := listBackupFiles()
		items, total, expired := applyRetention(items, r)
		answer = fmt.Sprintf("当前备份 %d 份，占用 %s；按保留策略（%d 份 / %d 天）判断，有 %d 份待清理。",
			len(items), humanSize(total), r.KeepCount, r.KeepDays, len(expired))
		if len(expired) > 0 {
			actions = append(actions, &timelineRef{Type: "resource", Path: "/upgrade", Label: "去清理"})
		}

	case strings.Contains(q, "磁盘") && (strings.Contains(q, "满") || strings.Contains(q, "预测") || strings.Contains(q, "趋势")):
		items := forecastItemsFor("disk")
		if len(items) == 0 {
			answer = "暂时没有取到磁盘使用率的预测数据（Prometheus 区间查询失败）。"
		} else {
			answer = "磁盘使用率预测（7 天窗口）："
			for _, it := range items {
				answer += fmt.Sprintf("\n· %s 当前 %.1f%%，7 天后预计 %.1f%%（每小时 %+.2f%%）%s",
					it.Target, it.Current, it.Forecast7d, it.Slope, it.ExhaustIn)
			}
		}

	case strings.Contains(q, "内存") && (strings.Contains(q, "满") || strings.Contains(q, "预测") || strings.Contains(q, "趋势")):
		items := forecastItemsFor("memory")
		if len(items) == 0 {
			answer = "暂时没有取到内存使用率的预测数据。"
		} else {
			answer = "内存使用率预测（7 天窗口）："
			for _, it := range items {
				answer += fmt.Sprintf("\n· %s 当前 %.1f%%，7 天后预计 %.1f%%（每小时 %+.2f%%）%s",
					it.Target, it.Current, it.Forecast7d, it.Slope, it.ExhaustIn)
			}
		}

	case strings.Contains(q, "根因") || strings.Contains(q, "为什么") || strings.Contains(q, "原因"):
		cands := rootCauseCandidates()
		if len(cands) == 0 {
			answer = "当前没有识别到明确的异常资源，因此没有根因候选。"
		} else {
			answer = "根因候选（按置信度排序）："
			for i, c := range cands {
				if i >= 3 {
					break
				}
				answer += fmt.Sprintf("\n· %s —— %s（置信度 %d）\n  证据：%s\n  建议：%s",
					c.Resource, c.Summary, c.Confidence, c.Evidence[0].Text, c.Advice)
			}
		}

	case strings.Contains(q, "告警"):
		clusters, raw := alertClusters()
		answer = fmt.Sprintf("当前活跃告警 %d 条，按类型聚类后 %d 类（降噪 %.1f%%）。", raw, len(clusters), compressRate(raw, len(clusters)))
		for i, cl := range clusters {
			if i >= 5 {
				break
			}
			answer += fmt.Sprintf("\n· %s（%d 条，%s）持续 %.0f 分钟，基线 %.0f 分钟",
				cl.Alertname, cl.Count, cl.Severity, cl.DurationMin, cl.BaselineMin)
		}
		actions = append(actions, &timelineRef{Type: "monitor", Path: "/monitoring", Label: "去监控中心"})

	case strings.Contains(q, "剧本") || strings.Contains(q, "自愈") || strings.Contains(q, "怎么修") || strings.Contains(q, "如何处理"):
		pbs := builtinPlaybooks()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if cl, err := getClients(); err == nil {
			for i := range pbs {
				evaluatePlaybook(ctx, cl, &pbs[i])
			}
		}
		answer = "可用的自动剧本："
		for _, pb := range pbs {
			hit := ""
			if pb.Matched {
				hit = "（已命中：" + pb.Target + "）"
			}
			answer += fmt.Sprintf("\n· [%s/%s] %s —— %s%s", pb.Category, pb.Risk, pb.Name, pb.Trigger, hit)
		}

	default:
		items := append(builtinKnowledge(), loadCustomKnowledge()...)
		scored := scoreKnowledge(items, req.Question)
		if len(scored) == 0 {
			answer = "没有在知识库里找到匹配条目。可以换个说法，或先在「告警降噪」「根因定位」里看实时数据。"
		} else {
			answer = "根据知识库："
			for _, sc := range scored {
				it := sc.Item
				answer += fmt.Sprintf("\n【%s】\n症状：%s\n步骤：", it.Title, it.Symptom)
				for i, s := range it.Steps {
					answer += fmt.Sprintf("\n  %d. %s", i+1, s)
				}
				if it.Playbook != "" {
					answer += "\n  可用自动剧本：" + it.Playbook
					actions = append(actions, &timelineRef{Type: "resource", Path: "/aiops", Label: "查看剧本"})
				}
			}
			refs = scoredRefs(scored)
		}
	}

	c.JSON(http.StatusOK, gin.H{"answer": answer, "refs": refs, "actions": actions})
}

// knowledgeScore 带打分的知识条目
type knowledgeScore struct {
	Item  knowledgeItem `json:"item"`
	Score int           `json:"score"`
}

// scoreKnowledge 按关键词给知识条目打分
func scoreKnowledge(items []knowledgeItem, question string) []knowledgeScore {
	qs := strings.ToLower(question)
	tokens := []string{}
	for _, w := range strings.Fields(qs) {
		if len([]rune(w)) > 1 {
			tokens = append(tokens, w)
		}
	}
	runes := []rune(qs)
	for i := 0; i+2 <= len(runes); i++ {
		tokens = append(tokens, string(runes[i:i+2]))
	}
	out := []knowledgeScore{}
	for _, it := range items {
		hay := strings.ToLower(it.Title + " " + it.Symptom + " " + strings.Join(it.Tags, " ") + " " + strings.Join(it.Steps, " "))
		score := 0
		for _, t := range tokens {
			if t == "" {
				continue
			}
			if strings.Contains(hay, t) {
				score += len([]rune(t))
			}
		}
		for _, tag := range it.Tags {
			if strings.Contains(qs, strings.ToLower(tag)) {
				score += 5
			}
		}
		if score > 0 {
			out = append(out, knowledgeScore{Item: it, Score: score})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}

// scoredRefs 取打分条目的引用
func scoredRefs(scored []knowledgeScore) []knowledgeItem {
	out := []knowledgeItem{}
	for _, s := range scored {
		out = append(out, s.Item)
	}
	return out
}

// forecastItemsFor 取指定维度的预测（供问答复用）
func forecastItemsFor(metric string) []forecastItem {
	end := time.Now()
	start := end.Add(-7 * 24 * time.Hour)
	expr := ""
	switch metric {
	case "disk":
		expr = `100 - 100 * node_filesystem_avail_bytes{mountpoint="/",fstype!~"tmpfs|overlay"} / node_filesystem_size_bytes{mountpoint="/",fstype!~"tmpfs|overlay"}`
	case "memory":
		expr = `100 * (1 - node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes)`
	case "cpu":
		expr = `100 - 100 * avg(rate(node_cpu_seconds_total{mode="idle"}[5m])) by (instance)`
	default:
		return nil
	}
	series, err := promRangeQuery(expr, start, end, time.Hour)
	if err != nil {
		return nil
	}
	out := []forecastItem{}
	ipToNode := nodeNameMap()
	for _, s := range series {
		target := s.Metric["nodename"]
		if target == "" {
			target = s.Metric["instance"]
		}
		if i := lastIndexByte(target, ':'); i > 0 {
			target = target[:i]
		}
		if name, ok := ipToNode[target]; ok && name != "" {
			target = name
		}
		slope, intercept, r2 := regression(s.Values)
		last := s.Values[len(s.Values)-1]
		fc := slope*(last.TS/3600+24*7) + intercept
		it := forecastItem{
			Target: target, Metric: metric, Current: round1(last.Val), Slope: round2(slope),
			Forecast7d: round1(fc), R2: round2(r2),
		}
		if slope > 0 && last.Val < 100 {
			need := (100 - last.Val) / slope
			if need > 0 && need < 24*90 {
				it.ExhaustIn = fmt.Sprintf("约 %d 天后达到 100%%", int((need+23.99)/24))
			}
		}
		out = append(out, it)
	}
	return out
}

// alertClusters 取告警簇（供问答复用）
func alertClusters() ([]alertCluster, int) {
	alerts, err := promActiveAlerts()
	if err != nil {
		return nil, 0
	}
	type key struct{ name, severity string }
	groups := map[key][]promAlert{}
	for _, a := range alerts {
		k := key{a.Labels["alertname"], a.Labels["severity"]}
		groups[k] = append(groups[k], a)
	}
	out := []alertCluster{}
	for k, list := range groups {
		cl := alertCluster{Alertname: k.name, Severity: k.severity, Count: len(list)}
		last := time.Time{}
		for _, a := range list {
			if a.ActiveAt.After(last) {
				last = a.ActiveAt
			}
		}
		cl.DurationMin = float64(int(time.Since(last).Minutes()))
		if base, err := alertBaselineMinutes(k.name); err == nil {
			cl.BaselineMin = base
		}
		out = append(out, cl)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Count > out[j].Count })
	return out, len(alerts)
}

// rootCauseCandidates 取根因候选（供问答复用）
func rootCauseCandidates() []rootCause {
	cl, err := getClients()
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out := []rootCause{}
	pods, _ := cl.Clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	for i := range pods.Items {
		p := &pods.Items[i]
		if p.Status.Phase == corev1.PodRunning && podReady(p) {
			continue
		}
		reason := string(p.Status.Phase)
		for _, cs := range p.Status.ContainerStatuses {
			if cs.State.Waiting != nil {
				reason = cs.State.Waiting.Reason
			} else if t := cs.LastTerminationState.Terminated; t != nil && t.Reason == "OOMKilled" {
				reason = "OOMKilled"
			}
		}
		out = append(out, rootCause{
			Resource: p.Namespace + "/" + p.Name, Kind: "Pod", Namespace: p.Namespace, Name: p.Name,
			Severity: "warning", Confidence: 40,
			Summary: "Pod " + reason,
			Evidence: []evidence{{Kind: "topology", Source: "kubelet",
				Text: fmt.Sprintf("Pod 状态 %s，原因 %s，节点 %s", p.Status.Phase, reason, p.Spec.NodeName), Weight: 40}},
			Advice: podAdvice(reason, p),
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Confidence > out[j].Confidence })
	return out
}
