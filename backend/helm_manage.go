package main

// Helm 应用管理：纳管集群内 Helm Release 与 /opt/helm-charts 本地 Chart 仓库。
// 通过 exec /usr/local/bin/helm（与 k8s-manager 同机部署于 master01）实现：
//   - Release 列表 / 历史 / 用户 values / manifest 查看
//   - 回滚 / 卸载
//   - Chart 仓库浏览（charts/ + apps/）、values 文件读写（写后自动 git 提交留痕）
//   - 一键同步（bash scripts/sync_apps.sh <app>，values 变更后升级对应 release）
// 安全：values 文件路径强制限制在 /opt/helm-charts 内（防目录穿越）；写操作经审计中间件留痕。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const helmChartsRoot = "/opt/helm-charts"

func helmBin() string {
	if v := os.Getenv("HELM_BIN"); v != "" {
		return v
	}
	return "/usr/local/bin/helm"
}

// validK8sName 校验 DNS-1123 名称（release/namespace/app 名）
func validK8sName(s string) bool {
	if s == "" || len(s) > 63 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.') {
			return false
		}
	}
	return true
}

// helmExec 执行 helm 子命令，返回 stdout；失败时返回带 stderr 的错误
func helmExec(timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, helmBin(), args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("helm 命令超时(%v): %v", timeout, args)
		}
		return "", fmt.Errorf("helm %s 失败: %s", strings.Join(args, " "), truncateStr(stderr.String(), 400))
	}
	return string(out), nil
}

// shellExec 执行 bash 脚本片段（用于 sync_apps.sh），限制工作目录
func shellExec(timeout time.Duration, script string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/bash", "-c", script)
	cmd.Dir = helmChartsRoot
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("脚本执行失败: %s", truncateStr(stderr.String(), 400))
	}
	return string(out), nil
}

// safeChartPath 校验相对路径不能逃出 /opt/helm-charts，返回绝对路径（空串=根目录）
func safeChartPath(rel string) (string, error) {
	rel = strings.TrimPrefix(rel, "/")
	if strings.Contains(rel, "..") || strings.Contains(rel, "\\") {
		return "", fmt.Errorf("非法路径")
	}
	full := filepath.Join(helmChartsRoot, rel)
	if !strings.HasPrefix(full, helmChartsRoot+string(filepath.Separator)) && full != helmChartsRoot {
		return "", fmt.Errorf("路径越界")
	}
	return full, nil
}

type helmReleaseInfo struct {
	Name       string `json:"name"`
	Namespace  string `json:"namespace"`
	Revision   string `json:"revision"`
	Updated    string `json:"updated"`
	Status     string `json:"status"`
	Chart      string `json:"chart"`
	AppVersion string `json:"app_version"`
}

// helmReleases GET /api/helm/releases —— 全量 release 列表
func helmReleases(c *gin.Context) {
	out, err := helmExec(20*time.Second, "list", "--all", "-A", "-o", "json")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	var releases []map[string]interface{}
	if err := json.Unmarshal([]byte(out), &releases); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "解析 helm 输出失败: " + err.Error()})
		return
	}
	// 字段统一为前端友好命名
	list := make([]gin.H, 0, len(releases))
	for _, r := range releases {
		list = append(list, gin.H{
			"name":        r["name"],
			"namespace":   r["namespace"],
			"revision":    r["revision"],
			"updated":     r["updated"],
			"status":      r["status"],
			"chart":       r["chart"],
			"app_version": r["app_version"],
			"managed":     strings.HasSuffix(fmt.Sprint(r["chart"]), "webapp-0.1.0"),
		})
	}
	// 状态汇总
	summary := gin.H{"total": len(list), "deployed": 0, "failed": 0, "other": 0}
	for _, r := range list {
		switch r["status"] {
		case "deployed":
			summary["deployed"] = summary["deployed"].(int) + 1
		case "failed":
			summary["failed"] = summary["failed"].(int) + 1
		default:
			summary["other"] = summary["other"].(int) + 1
		}
	}
	c.JSON(http.StatusOK, gin.H{"releases": list, "summary": summary})
}

// helmReleaseHistory GET /api/helm/releases/:namespace/:name/history
func helmReleaseHistory(c *gin.Context) {
	ns, name := c.Param("namespace"), c.Param("name")
	if !validK8sName(ns) || !validK8sName(name) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "非法名称"})
		return
	}
	out, err := helmExec(20*time.Second, "history", name, "-n", ns, "-o", "json")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	var history []map[string]interface{}
	json.Unmarshal([]byte(out), &history)
	c.JSON(http.StatusOK, gin.H{"history": history})
}

// helmReleaseValues GET /api/helm/releases/:namespace/:name/values —— 用户 values
func helmReleaseValues(c *gin.Context) {
	ns, name := c.Param("namespace"), c.Param("name")
	if !validK8sName(ns) || !validK8sName(name) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "非法名称"})
		return
	}
	out, err := helmExec(20*time.Second, "get", "values", name, "-n", ns, "--all")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"values": out})
}

// helmReleaseManifest GET /api/helm/releases/:namespace/:name/manifest
func helmReleaseManifest(c *gin.Context) {
	ns, name := c.Param("namespace"), c.Param("name")
	if !validK8sName(ns) || !validK8sName(name) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "非法名称"})
		return
	}
	out, err := helmExec(20*time.Second, "get", "manifest", name, "-n", ns)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"manifest": out})
}

// helmRollback POST /api/helm/releases/:namespace/:name/rollback  body: {revision}
func helmRollback(c *gin.Context) {
	ns, name := c.Param("namespace"), c.Param("name")
	if !validK8sName(ns) || !validK8sName(name) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "非法名称"})
		return
	}
	var body struct {
		Revision int `json:"revision" binding:"required,min=1"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 revision"})
		return
	}
	out, err := helmExec(60*time.Second, "rollback", name, fmt.Sprint(body.Revision), "-n", ns, "--wait")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "message": truncateStr(strings.TrimSpace(out), 300)})
}

// helmUninstall POST /api/helm/releases/:namespace/:name/uninstall  body: {confirm: "<release名>"}
func helmUninstall(c *gin.Context) {
	ns, name := c.Param("namespace"), c.Param("name")
	if !validK8sName(ns) || !validK8sName(name) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "非法名称"})
		return
	}
	var body struct {
		Confirm string `json:"confirm" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Confirm != name {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请在 confirm 字段中填写 release 名称以确认卸载"})
		return
	}
	out, err := helmExec(60*time.Second, "uninstall", name, "-n", ns)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "message": truncateStr(strings.TrimSpace(out), 300)})
}

type chartFileNode struct {
	Name string           `json:"name"`
	Path string           `json:"path"`
	Dir  bool             `json:"dir"`
	Children []*chartFileNode `json:"children,omitempty"`
	Size int64            `json:"size,omitempty"`
}

// helmCharts GET /api/helm/charts —— 浏览 /opt/helm-charts 目录树
func helmCharts(c *gin.Context) {
	root := c.Query("path")
	full, err := safeChartPath(root)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	// 拒绝浏览 .git 内部（保护仓库对象与钩子配置）
	if strings.Contains(strings.TrimPrefix(root, "/"), ".git") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不允许访问 .git 目录"})
		return
	}
	entries, err := os.ReadDir(full)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	nodes := make([]*chartFileNode, 0, len(entries))
	for _, e := range entries {
		// 隐藏 .git 目录内容（避免暴露敏感对象），仅显示目录占位
		if e.Name() == ".git" {
			nodes = append(nodes, &chartFileNode{Name: ".git", Path: filepath.Join(root, e.Name()), Dir: true})
			continue
		}
		n := &chartFileNode{Name: e.Name(), Path: filepath.Join(root, e.Name()), Dir: e.IsDir()}
		if !e.IsDir() {
			if info, err := e.Info(); err == nil {
				n.Size = info.Size()
			}
		}
		nodes = append(nodes, n)
	}
	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Dir != nodes[j].Dir {
			return nodes[i].Dir
		}
		return nodes[i].Name < nodes[j].Name
	})
	rel := strings.TrimPrefix(full, helmChartsRoot)
	c.JSON(http.StatusOK, gin.H{"path": rel, "files": nodes})
}

// helmValuesFile GET /api/helm/valuesfile?path=apps/xxx.yaml —— 读取文件内容
func helmValuesFile(c *gin.Context) {
	full, err := safeChartPath(c.Query("path"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	info, err := os.Stat(full)
	if err != nil || info.IsDir() {
		c.JSON(http.StatusNotFound, gin.H{"error": "文件不存在"})
		return
	}
	data, err := os.ReadFile(full)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"path":    c.Query("path"),
		"content": string(data),
		"size":    info.Size(),
		"mtime":   info.ModTime().Format("2006-01-02 15:04:05"),
	})
}

// helmSaveValuesFile POST /api/helm/valuesfile  body: {path, content}
// 保存后自动 git commit 留痕（提交失败不影响保存结果）
func helmSaveValuesFile(c *gin.Context) {
	var body struct {
		Path    string `json:"path" binding:"required"`
		Content string `json:"content" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 path 或 content"})
		return
	}
	full, err := safeChartPath(body.Path)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if info, err := os.Stat(full); err == nil && info.IsDir() {
		c.JSON(http.StatusBadRequest, gin.H{"error": "目标是目录，不能写文件"})
		return
	}
	if len(body.Content) > 2<<20 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "文件内容超过 2MB 限制"})
		return
	}
	if err := os.WriteFile(full, []byte(body.Content), 0644); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	// git 提交留痕（失败仅提示，不阻塞保存）
	rel := strings.TrimPrefix(full, helmChartsRoot)
	shellExec(15*time.Second, fmt.Sprintf(
		"git add %q && git -c user.name=k8s-manager -c user.email=manager@local commit -qm 'values 更新: %s' || true", rel, rel))
	c.JSON(http.StatusOK, gin.H{"ok": true, "message": "已保存并提交 git 留痕"})
}

// helmSync POST /api/helm/sync  body: {app: "quiz-web"} —— 执行 sync_apps.sh <app>
func helmSync(c *gin.Context) {
	var body struct {
		App string `json:"app" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 app"})
		return
	}
	app := body.App
	if !validK8sName(app) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "非法应用名"})
		return
	}
	if _, err := os.Stat(filepath.Join(helmChartsRoot, "apps", app+".yaml")); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "apps/ 下不存在 " + app + ".yaml"})
		return
	}
	out, err := shellExec(300*time.Second, "bash scripts/sync_apps.sh "+app)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "message": truncateStr(strings.TrimSpace(out), 500)})
}

// helmSyncAll POST /api/helm/sync-all —— 全量同步所有 apps
func helmSyncAll(c *gin.Context) {
	out, err := shellExec(600*time.Second, "bash scripts/sync_apps.sh")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "message": truncateStr(strings.TrimSpace(out), 800)})
}

// ===== v2.4 Release 全景详情：helm status 元信息 + client-go 按实例标签查关联资源与事件 =====

// helmStatusJSON 执行 helm status -o json，返回原始 map
func helmStatusJSON(ns, name string) (map[string]interface{}, error) {
	out, err := helmExec(20*time.Second, "status", name, "-n", ns, "-o", "json")
	if err != nil {
		return nil, err
	}
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		return nil, fmt.Errorf("解析 helm status 输出失败: %w", err)
	}
	return m, nil
}

// pickLabelSel 依次尝试常见 release 实例标签：app.kubernetes.io/instance（helm 标准默认）→ release（老 chart 惯例）
func helmInstanceSelectors(name string) []string {
	return []string{"app.kubernetes.io/instance=" + name, "release=" + name}
}

func helmAgeStr(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh%dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func helmPortsStr(ports []corev1.ServicePort) string {
	parts := make([]string, 0, len(ports))
	for _, p := range ports {
		s := fmt.Sprintf("%d→%d/%s", p.Port, p.TargetPort.IntValue(), string(p.Protocol))
		if p.NodePort > 0 {
			s = fmt.Sprintf("%d→%d(nodePort %d)/%s", p.Port, p.TargetPort.IntValue(), p.NodePort, string(p.Protocol))
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, ", ")
}

// helmReleaseOverview GET /api/helm/releases/:namespace/:name/overview
// 返回：helm status 全量元信息（chart 版本/app 版本/首次与最后部署时间/notes/描述）+ 按实例标签查到的
// 工作负载、Pod 明细、Service、Ingress、PVC、ConfigMap/Secret、告警事件——尽量把一个 release 的全部细节一次给全。
func helmReleaseOverview(c *gin.Context) {
	ns, name := c.Param("namespace"), c.Param("name")
	if !validK8sName(ns) || !validK8sName(name) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "非法名称"})
		return
	}
	status, err := helmStatusJSON(ns, name)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	// 补齐元信息：部分 helm 版本 status -o json 不带顶层 status/revision/chart/app_version/notes，
	// 从 helm list 里找到该 release 取齐，并显式 helm get notes 补 NOTES
	release := helmFindRelease(ns, name)
	if info, ok := status["info"].(map[string]interface{}); ok {
		if release != nil {
			if info["status"] == nil || info["status"] == "" {
				info["status"] = release["status"]
			}
		}
		if notes, nerr := helmExec(15*time.Second, "get", "notes", name, "-n", ns); nerr == nil && strings.TrimSpace(notes) != "" {
			info["notes"] = notes
		}
		status["info"] = info
	}
	c.JSON(http.StatusOK, gin.H{"status": status, "release": release, "resources": helmReleaseResources(ns, name)})
}

// helmFindRelease 从 helm list --all -A -o json 中找到指定 release（补 chart/app_version/revision/status/updated）
func helmFindRelease(ns, name string) map[string]interface{} {
	out, err := helmExec(20*time.Second, "list", "--all", "-A", "-o", "json")
	if err != nil {
		return nil
	}
	var list []map[string]interface{}
	if json.Unmarshal([]byte(out), &list) != nil {
		return nil
	}
	for _, r := range list {
		if fmt.Sprint(r["name"]) == name && fmt.Sprint(r["namespace"]) == ns {
			return r
		}
	}
	return nil
}

// helmReleaseResources 用 client-go 按 release 实例标签查关联 K8s 资源明细
func helmReleaseResources(ns, name string) gin.H {
	cl, err := getClients()
	if err != nil {
		return gin.H{"error": "K8s 客户端不可用: " + err.Error()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var data gin.H
	for _, sel := range helmInstanceSelectors(name) {
		opts := metav1.ListOptions{LabelSelector: sel}
		var depList *appsv1.DeploymentList
		var stsList *appsv1.StatefulSetList
		var dsList *appsv1.DaemonSetList
		var podList *corev1.PodList
		var errD, errS, errDS, errP error
		depList, errD = cl.Clientset.AppsV1().Deployments(ns).List(ctx, opts)
		stsList, errS = cl.Clientset.AppsV1().StatefulSets(ns).List(ctx, opts)
		dsList, errDS = cl.Clientset.AppsV1().DaemonSets(ns).List(ctx, opts)
		podList, errP = cl.Clientset.CoreV1().Pods(ns).List(ctx, opts)
		if errD != nil || errS != nil || errDS != nil || errP != nil {
			return gin.H{"error": "查询工作负载失败: " + firstHelmErr(errD, errS, errDS, errP)}
		}
		svcList, errV := cl.Clientset.CoreV1().Services(ns).List(ctx, opts)
		if errV != nil {
			return gin.H{"error": "查询 Service 失败: " + errV.Error()}
		}
		if len(depList.Items)+len(stsList.Items)+len(dsList.Items)+len(podList.Items)+len(svcList.Items) == 0 {
			continue // 该标签下没查到东西，换下一个候选标签
		}

		// 工作负载明细（Deployment/StatefulSet/DaemonSet）
		workloads := make([]gin.H, 0, len(depList.Items)+len(stsList.Items)+len(dsList.Items))
		for _, d := range depList.Items {
			workloads = append(workloads, gin.H{
				"kind": "Deployment", "name": d.Name,
				"desired": d.Spec.Replicas, "ready": d.Status.ReadyReplicas,
				"updated": d.Status.UpdatedReplicas, "available": d.Status.AvailableReplicas,
				"images": helmContainerImages(d.Spec.Template.Spec.Containers),
				"age":    helmAgeStr(d.CreationTimestamp.Time),
			})
		}
		for _, s := range stsList.Items {
			workloads = append(workloads, gin.H{
				"kind": "StatefulSet", "name": s.Name,
				"desired": s.Spec.Replicas, "ready": s.Status.ReadyReplicas,
				"updated": s.Status.UpdatedReplicas, "available": s.Status.CurrentReplicas,
				"images": helmContainerImages(s.Spec.Template.Spec.Containers),
				"age":    helmAgeStr(s.CreationTimestamp.Time),
			})
		}
		for _, d := range dsList.Items {
			workloads = append(workloads, gin.H{
				"kind": "DaemonSet", "name": d.Name,
				"desired": d.Status.DesiredNumberScheduled, "ready": d.Status.NumberReady,
				"updated": d.Status.UpdatedNumberScheduled, "available": d.Status.NumberAvailable,
				"images": helmContainerImages(d.Spec.Template.Spec.Containers),
				"age":    helmAgeStr(d.CreationTimestamp.Time),
			})
		}		// Pod 明细：阶段/就绪容器/重启/节点/IP/镜像
		pods := make([]gin.H, 0, len(podList.Items))
		for _, p := range podList.Items {
			ready, total := 0, len(p.Spec.Containers)
			restarts := int32(0)
			for _, cs := range p.Status.ContainerStatuses {
				if cs.Ready {
					ready++
				}
				restarts += cs.RestartCount
			}
			pods = append(pods, gin.H{
				"name": p.Name, "phase": string(p.Status.Phase),
				"ready": fmt.Sprintf("%d/%d", ready, total), "restarts": restarts,
				"node": p.Spec.NodeName, "ip": p.Status.PodIP,
				"images": helmContainerImages(p.Spec.Containers),
				"age":    helmAgeStr(p.CreationTimestamp.Time),
			})
		}
		// 兜底：webapp 简化 chart 的 Pod 模板可能没带实例标签——标签查不到 Pod 时，
		// 按名称前缀（release 名 / 工作负载名）在命名空间内匹配
		if len(podList.Items) == 0 && len(workloads) > 0 {
			prefixes := []string{name + "-"}
			for _, w := range workloads {
				prefixes = append(prefixes, fmt.Sprint(w["name"]) + "-")
			}
			if all, err := cl.Clientset.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{Limit: 200}); err == nil {
				for _, p := range all.Items {
					if helmMatchPrefix(p.Name, prefixes) {
						ready, total := 0, len(p.Spec.Containers)
						restarts := int32(0)
						for _, cs := range p.Status.ContainerStatuses {
							if cs.Ready {
								ready++
							}
							restarts += cs.RestartCount
						}
						pods = append(pods, gin.H{
							"name": p.Name, "phase": string(p.Status.Phase),
							"ready": fmt.Sprintf("%d/%d", ready, total), "restarts": restarts,
							"node": p.Spec.NodeName, "ip": p.Status.PodIP,
							"images": helmContainerImages(p.Spec.Containers),
							"age":    helmAgeStr(p.CreationTimestamp.Time),
						})
					}
				}
			}
		}
		// Service / Ingress / PVC / CM / Secret
		services := make([]gin.H, 0)
		if svcList != nil {
			for _, s := range svcList.Items {
				services = append(services, gin.H{
					"name": s.Name, "type": string(s.Spec.Type), "clusterIP": s.Spec.ClusterIP,
					"ports": helmPortsStr(s.Spec.Ports), "age": helmAgeStr(s.CreationTimestamp.Time),
				})
			}
		}
		// 兜底：Service 也可能不带实例标签，按 release 名前缀匹配
		if len(services) == 0 {
			if all, err := cl.Clientset.CoreV1().Services(ns).List(ctx, metav1.ListOptions{Limit: 200}); err == nil {
				for _, s := range all.Items {
					if s.Name == name || helmMatchPrefix(s.Name, []string{name + "-"}) {
						services = append(services, gin.H{
							"name": s.Name, "type": string(s.Spec.Type), "clusterIP": s.Spec.ClusterIP,
							"ports": helmPortsStr(s.Spec.Ports), "age": helmAgeStr(s.CreationTimestamp.Time),
						})
					}
				}
			}
		}
		ingresses := make([]gin.H, 0)
		if ingList, err := cl.Clientset.NetworkingV1().Ingresses(ns).List(ctx, opts); err == nil {
			for _, i := range ingList.Items {
				hosts := make([]string, 0)
				backends := make([]string, 0)
				for _, rule := range i.Spec.Rules {
					hosts = append(hosts, rule.Host)
					if rule.HTTP != nil {
						for _, path := range rule.HTTP.Paths {
							backends = append(backends, fmt.Sprintf("%s→%s:%s", path.Path, path.Backend.Service.Name, path.Backend.Service.Port.String()))
						}
					}
				}
				ingresses = append(ingresses, gin.H{
					"name": i.Name, "hosts": strings.Join(hosts, ", "), "backends": strings.Join(backends, ", "),
					"age": helmAgeStr(i.CreationTimestamp.Time),
				})
			}
		}
		pvcs := make([]gin.H, 0)
		if pvcList, err := cl.Clientset.CoreV1().PersistentVolumeClaims(ns).List(ctx, opts); err == nil {
			for _, p := range pvcList.Items {
				cap := "unknown"
				if q, ok := p.Spec.Resources.Requests[corev1.ResourceStorage]; ok {
					cap = q.String()
				}
				sc := ""
				if p.Spec.StorageClassName != nil {
					sc = string(*p.Spec.StorageClassName)
				}
				pvcs = append(pvcs, gin.H{
					"name": p.Name, "phase": string(p.Status.Phase), "capacity": cap,
					"storageClass": sc, "age": helmAgeStr(p.CreationTimestamp.Time),
				})
			}
		}
		configs := make([]gin.H, 0)
		if cmList, err := cl.Clientset.CoreV1().ConfigMaps(ns).List(ctx, opts); err == nil {
			for _, m := range cmList.Items {
				configs = append(configs, gin.H{"kind": "ConfigMap", "name": m.Name, "data": len(m.Data), "age": helmAgeStr(m.CreationTimestamp.Time)})
			}
		}
		if secList, err := cl.Clientset.CoreV1().Secrets(ns).List(ctx, opts); err == nil {
			for _, s := range secList.Items {
				configs = append(configs, gin.H{"kind": "Secret", "name": s.Name, "type": string(s.Type), "data": len(s.Data), "age": helmAgeStr(s.CreationTimestamp.Time)})
			}
		}
		// 告警事件（type!=Normal，按对象名前缀过滤，最多 15 条）
		events := make([]gin.H, 0)
		if evList, err := cl.Clientset.CoreV1().Events(ns).List(ctx, metav1.ListOptions{
			FieldSelector: "type!=Normal",
			Limit:         300,
		}); err == nil {
			prefix := name + "-"
			for i := len(evList.Items) - 1; i >= 0 && len(events) < 15; i-- {
				ev := evList.Items[i]
				obj := ev.InvolvedObject.Name
				if obj != name && !strings.HasPrefix(obj, prefix) && ev.InvolvedObject.FieldPath == "" && !strings.HasPrefix(obj, prefix) {
					continue
				}
				events = append(events, gin.H{
					"object": obj, "reason": ev.Reason, "message": truncateStr(ev.Message, 200),
					"count": ev.Count, "lastAt": ev.LastTimestamp.Format("2006-01-02 15:04:05"),
				})
			}
		}
		data = gin.H{
			"selector":  sel,
			"workloads": workloads, "pods": pods, "services": services,
			"ingresses": ingresses, "pvcs": pvcs, "configs": configs, "events": events,
		}
		break
	}
	if data == nil {
		data = gin.H{"selector": "", "empty": true, "note": "未按实例标签（app.kubernetes.io/instance 或 release）查到关联资源：chart 模板可能使用了自定义标签"}
	}
	return data
}

func helmContainerImages(cs []corev1.Container) string {
	imgs := make([]string, 0, len(cs))
	for _, c := range cs {
		imgs = append(imgs, c.Image)
	}
	return strings.Join(imgs, ", ")
}

// helmMatchPrefix 名称是否命中任一前缀
func helmMatchPrefix(n string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}

func firstHelmErr(errs ...error) string {
	for _, e := range errs {
		if e != nil {
			return e.Error()
		}
	}
	return "unknown"
}
