package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	yamlutil "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

// getRegistry 返回资源定义列表（供前端动态渲染菜单与表格）
func getRegistry(c *gin.Context) {
	list := make([]*ResourceDef, 0, len(registry))
	for _, d := range registry {
		list = append(list, d)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Kind < list[j].Kind })
	c.JSON(http.StatusOK, gin.H{"resources": list})
}

// listResources 通用资源列表
func listResources(c *gin.Context) {
	cl, err := getClients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	kind := c.Param("kind")
	def, ok := registry[kind]
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的资源类型: " + kind})
		return
	}
	ns := c.Query("namespace")
	if def.Namespaced && ns == "" {
		ns = "all"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var list *unstructured.UnstructuredList
	if def.Namespaced && ns != "all" {
		list, err = cl.Dynamic.Resource(def.GVR).Namespace(ns).List(ctx, metav1.ListOptions{})
	} else {
		list, err = cl.Dynamic.Resource(def.GVR).List(ctx, metav1.ListOptions{})
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	items := make([]map[string]interface{}, 0, len(list.Items))
	for i := range list.Items {
		items = append(items, flattenObject(&list.Items[i], def))
	}
	// 按创建时间倒序
	sort.SliceStable(items, func(i, j int) bool {
		ti, _ := items[i]["metadata.creationTimestamp"].(string)
		tj, _ := items[j]["metadata.creationTimestamp"].(string)
		return ti > tj
	})
	c.JSON(http.StatusOK, gin.H{
		"kind":     kind,
		"kindName": def.KindName,
		"columns":  def.Columns,
		"items":    items,
		"total":    len(items),
	})
}

// flattenObject 把 K8s 对象按 registry 的列定义拍平成前端易用的 map，同时保留原始 metadata
func flattenObject(u *unstructured.Unstructured, def *ResourceDef) map[string]interface{} {
	m := make(map[string]interface{})
	for _, col := range def.Columns {
		m[col.Key] = getPath(u.Object, col.Key)
	}
	// 附加常用字段
	m["_name"] = u.GetName()
	m["_namespace"] = u.GetNamespace()
	m["_uid"] = string(u.GetUID())
	m["_labels"] = u.GetLabels()
	m["_annotations"] = u.GetAnnotations()
	m["_status"] = getPath(u.Object, "status")
	m["_phase"] = fmt.Sprint(getPath(u.Object, "status.phase"))
	m["_age"] = ageString(getPath(u.Object, "metadata.creationTimestamp"))
	// phase 兜底：很多资源没有 status.phase，用 conditions 推断
	if m["_phase"] == "<nil>" || m["_phase"] == "" {
		m["_phase"] = inferPhase(u, def.Kind)
	}
	return m
}

// inferPhase 根据资源类型推断一个可读状态
func inferPhase(u *unstructured.Unstructured, kind string) string {
	switch kind {
	case "deployments", "statefulsets", "replicasets":
		repl := fmt.Sprint(getPath(u.Object, "status.replicas"))
		ready := fmt.Sprint(getPath(u.Object, "status.readyReplicas"))
		avail := fmt.Sprint(getPath(u.Object, "status.availableReplicas"))
		desired := fmt.Sprint(getPath(u.Object, "spec.replicas"))
		if avail != "" && avail != "<nil>" && avail == desired {
			return "Ready"
		}
		if ready != "" && ready != "<nil>" && ready != "0" {
			return "Partial"
		}
		return "Pending(" + repl + "/" + desired + ")"
	case "daemonsets":
		desired := fmt.Sprint(getPath(u.Object, "status.desiredNumberScheduled"))
		ready := fmt.Sprint(getPath(u.Object, "status.numberReady"))
		if desired == ready && desired != "0" {
			return "Ready"
		}
		return "Pending(" + ready + "/" + desired + ")"
	case "pods":
		return fmt.Sprint(getPath(u.Object, "status.phase"))
	case "jobs":
		if fmt.Sprint(getPath(u.Object, "status.succeeded")) == "1" {
			return "Complete"
		}
		if n := toInt(getPath(u.Object, "status.failed")); n > 0 {
			return "Failed"
		}
		return "Running"
	case "persistentvolumeclaims", "persistentvolumes":
		return fmt.Sprint(getPath(u.Object, "status.phase"))
	default:
		return "Active"
	}
}

// getPath 按点分路径从 map 取值，支持 [0] 数组下标
func getPath(obj map[string]interface{}, path string) interface{} {
	if path == "" {
		return obj
	}
	parts := strings.Split(path, ".")
	var cur interface{} = obj
	for _, part := range parts {
		key, idx := part, -1
		ifbracket := strings.Index(part, "[")
		if ifbracket >= 0 && strings.HasSuffix(part, "]") {
			key = part[:ifbracket]
			idxStr := part[ifbracket+1 : len(part)-1]
			idx, _ = strconv.Atoi(idxStr)
		}
		m, ok := cur.(map[string]interface{})
		if !ok {
			return nil
		}
		cur = m[key]
		if idx >= 0 {
			arr, ok := cur.([]interface{})
			if !ok || idx >= len(arr) {
				return nil
			}
			cur = arr[idx]
		}
	}
	return cur
}

func toInt(v interface{}) int {
	switch n := v.(type) {
	case int64:
		return int(n)
	case float64:
		return int(n)
	case int:
		return n
	case string:
		i, _ := strconv.Atoi(n)
		return i
	default:
		return 0
	}
}

// ageString 把 RFC3339 时间转为 "2y103d" / "15m" 形式
func ageString(v interface{}) string {
	s, ok := v.(string)
	if !ok || s == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return s
	}
	d := time.Since(t)
	switch {
	case d >= 365*24*time.Hour:
		y := int(d.Hours() / 24 / 365)
		rem := d - time.Duration(y)*365*24*time.Hour
		return fmt.Sprintf("%dy%dd", y, int(rem.Hours()/24))
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d >= time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d >= time.Minute:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	default:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
}

// getResourceYAML 获取单个资源原始 YAML
func getResourceYAML(c *gin.Context) {
	cl, err := getClients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	kind, ns, name := c.Param("kind"), c.Param("namespace"), c.Param("name")
	def, ok := registry[kind]
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的资源类型"})
		return
	}
	ctx := context.Background()
	var u *unstructured.Unstructured
	if def.Namespaced {
		u, err = cl.Dynamic.Resource(def.GVR).Namespace(ns).Get(ctx, name, metav1.GetOptions{})
	} else {
		u, err = cl.Dynamic.Resource(def.GVR).Get(ctx, name, metav1.GetOptions{})
	}
	if err != nil {
		writeK8sError(c, err)
		return
	}
	// 清理系统字段
	clean(u.Object)
	data, _ := json.Marshal(u.Object)
	yamlBytes, _ := yaml.JSONToYAML(data)
	c.JSON(http.StatusOK, gin.H{"name": name, "namespace": ns, "yaml": string(yamlBytes)})
}

// unstructuredFields 清理 metadata 中的运行时字段，让导出的 YAML 干净可重新 apply
func clean(obj map[string]interface{}) {
	md, _ := obj["metadata"].(map[string]interface{})
	if md != nil {
		for _, k := range []string{"creationTimestamp", "resourceVersion", "uid", "generation", "managedFields", "selfLink", "generation"} {
			delete(md, k)
		}
	}
	delete(obj, "status")
}

// applyResource 创建或更新资源（接收 YAML）
func applyResource(c *gin.Context) {
	cl, err := getClients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "读取请求体失败"})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 支持多文档 YAML（用 --- 分隔），逐个创建
	docs := splitYAMLDocs(string(body))
	created := make([]string, 0, len(docs))
	for _, doc := range docs {
		if strings.TrimSpace(doc) == "" {
			continue
		}
		jsonData, err := yamlutil.ToJSON([]byte(doc))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "YAML 解析失败: " + err.Error()})
			return
		}
		var raw map[string]interface{}
		if err := json.Unmarshal(jsonData, &raw); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "JSON 解析失败: " + err.Error()})
			return
		}
		obj := &unstructured.Unstructured{Object: raw}
		gvk := obj.GroupVersionKind()
		if gvk.Kind == "" || gvk.Version == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "YAML 缺少 apiVersion/kind"})
			return
		}
		def := findDefByGVK(gvk)
		if def == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("不支持的 GVK: %s", gvk.String())})
			return
		}
		ns := obj.GetNamespace()
		if ns == "" {
			ns = "default"
		}
		var res *unstructured.Unstructured
		if def.Namespaced {
			res, err = cl.Dynamic.Resource(def.GVR).Namespace(ns).Create(ctx, obj, metav1.CreateOptions{})
		} else {
			res, err = cl.Dynamic.Resource(def.GVR).Create(ctx, obj, metav1.CreateOptions{})
		}
		if err != nil {
			writeK8sError(c, err)
			return
		}
		created = append(created, res.GetKind()+"/"+res.GetName())
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "创建成功", "created": created})
}

// splitYAMLDocs 按行首的 --- 拆分多文档 YAML
func splitYAMLDocs(s string) []string {
	var docs []string
	var cur []string
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) == "---" {
			docs = append(docs, strings.Join(cur, "\n"))
			cur = nil
			continue
		}
		cur = append(cur, line)
	}
	docs = append(docs, strings.Join(cur, "\n"))
	return docs
}

func findDefByGVK(gvk schema.GroupVersionKind) *ResourceDef {
	for _, d := range registry {
		if d.Group == gvk.Group && d.Version == gvk.Version && strings.EqualFold(d.Resource, pluralize(gvk.Kind)) {
			return d
		}
	}
	return nil
}

func pluralize(kind string) string {
	k := strings.ToLower(kind)
	switch {
	case strings.HasSuffix(k, "y"):
		return k[:len(k)-1] + "ies"
	case strings.HasSuffix(k, "s"):
		return k
	default:
		return k + "s"
	}
}

// deleteResource 删除资源
func deleteResource(c *gin.Context) {
	cl, err := getClients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	kind, ns, name := c.Param("kind"), c.Param("namespace"), c.Param("name")
	def, ok := registry[kind]
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的资源类型"})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if def.Namespaced {
		err = cl.Dynamic.Resource(def.GVR).Namespace(ns).Delete(ctx, name, metav1.DeleteOptions{})
	} else {
		err = cl.Dynamic.Resource(def.GVR).Delete(ctx, name, metav1.DeleteOptions{})
	}
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "删除成功"})
}

// scaleResource 扩缩容（Deployment/StatefulSet）
func scaleResource(c *gin.Context) {
	cl, err := getClients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	kind, ns, name := c.Param("kind"), c.Param("namespace"), c.Param("name")
	var req struct {
		Replicas int32 `json:"replicas" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "replicas 参数错误"})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	switch kind {
	case "deployments":
		_, err = cl.Clientset.AppsV1().Deployments(ns).UpdateScale(ctx, name,
			&autoscalingv1.Scale{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
				Spec: autoscalingv1.ScaleSpec{Replicas: req.Replicas}}, metav1.UpdateOptions{})
	case "statefulsets":
		_, err = cl.Clientset.AppsV1().StatefulSets(ns).UpdateScale(ctx, name,
			&autoscalingv1.Scale{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
				Spec: autoscalingv1.ScaleSpec{Replicas: req.Replicas}}, metav1.UpdateOptions{})
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "该资源类型不支持扩缩容"})
		return
	}
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "扩缩容成功", "replicas": req.Replicas})
}

// restartWorkload 重启工作负载（通过打 rollout 时间戳注解触发滚动更新）
func restartWorkload(c *gin.Context) {
	cl, err := getClients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	kind, ns, name := c.Param("kind"), c.Param("namespace"), c.Param("name")
	def, ok := registry[kind]
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的资源类型"})
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	u, err := cl.Dynamic.Resource(def.GVR).Namespace(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	tmpl, found, _ := unstructured.NestedMap(u.Object, "spec", "template", "metadata", "annotations")
	if !found || tmpl == nil {
		tmpl = map[string]interface{}{}
	}
	tmpl["k8s-manager/restartedAt"] = time.Now().Format(time.RFC3339)
	_ = unstructured.SetNestedMap(u.Object, tmpl, "spec", "template", "metadata", "annotations")
	_, err = cl.Dynamic.Resource(def.GVR).Namespace(ns).Update(ctx, u, metav1.UpdateOptions{})
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "已触发滚动重启"})
}

// podLogs 获取 Pod 日志
func podLogs(c *gin.Context) {
	cl, err := getClients()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	ns, name := c.Param("namespace"), c.Param("name")
	container := c.Query("container")
	tail := c.Query("tail")
	if tail == "" {
		tail = "200"
	}
	tailLines, _ := strconv.ParseInt(tail, 10, 64)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req := cl.Clientset.CoreV1().Pods(ns).GetLogs(name, &corev1.PodLogOptions{
		Container: container,
		TailLines: &tailLines,
	})
	stream, err := req.Stream(ctx)
	if err != nil {
		writeK8sError(c, err)
		return
	}
	defer stream.Close()
	data, err := io.ReadAll(stream)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"namespace": ns, "pod": name, "container": container, "logs": string(data)})
}

// writeK8sError 统一输出 K8s 错误
func writeK8sError(c *gin.Context, err error) {
	if apierrors.IsNotFound(err) {
		c.JSON(http.StatusNotFound, gin.H{"error": "资源不存在"})
		return
	}
	if apierrors.IsForbidden(err) {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权限: " + err.Error()})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
}
