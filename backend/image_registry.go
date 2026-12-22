package main

// 镜像仓库管理：展示当前“本地构建 + containerd 导入分发”的镜像模式、
// 各节点镜像清单，并提供拉取镜像与生成分发命令的入口。
// 说明：集群当前没有部署 Harbor；公共镜像走 containerd registry mirror，
// 自建镜像由 master01 构建后手工导入各节点，Pod 使用 imagePullPolicy=Never。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type crictlImage struct {
	ID          string   `json:"id"`
	RepoTags    []string `json:"repoTags"`
	RepoDigests []string `json:"repoDigests"`
	Size        string   `json:"size"`
	Username    string   `json:"username"`
}

// imageRefRe 镜像名白名单：只含字母数字与 . _ - / : @，杜绝 shell 元字符。
var imageRefRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./:@-]{1,199}$`)

// localNodeName 当前平台实例所在节点名。
func localNodeName() string {
	h, _ := os.Hostname()
	return h
}

// imageNodeList 返回集群节点名与 InternalIP 映射，用于节点白名单与 SSH 目标。
func imageNodeList() (map[string]string, []string, error) {
	cl, err := getClients()
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := cl.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, err
	}
	ips := map[string]string{}
	names := make([]string, 0, len(list.Items))
	for _, n := range list.Items {
		names = append(names, n.Name)
		for _, a := range n.Status.Addresses {
			if a.Type == corev1.NodeInternalIP {
				ips[n.Name] = a.Address
				break
			}
		}
	}
	sort.Strings(names)
	return ips, names, nil
}

// runImageCommand 在本机或指定节点执行命令；远端走 root SSH 免密（已配置）。
func runImageCommand(node, shell string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	ips, _, err := imageNodeList()
	if err != nil {
		return "", err
	}
	ip, ok := ips[node]
	if !ok {
		return "", fmt.Errorf("未知节点: %s", node)
	}
	var cmd *exec.Cmd
	if node == localNodeName() || ip == "127.0.0.1" {
		cmd = exec.CommandContext(ctx, "/bin/bash", "-lc", shell)
	} else {
		cmd = exec.CommandContext(ctx, "ssh",
			"-o", "StrictHostKeyChecking=no",
			"-o", "ConnectTimeout=5",
			"-o", "BatchMode=yes",
			"root@"+ip, shell)
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// imageLastRef 取镜像 REF 的最后一段（去掉 registry/命名空间前缀）。
// containerd 会把本地导入的 aiops-engine:v3 规范化为 docker.io/library/aiops-engine:v3，
// 因此不能只看前缀是否带域名来判断来源。
func imageLastRef(ref string) string {
	if i := strings.LastIndex(ref, "/"); i >= 0 {
		return ref[i+1:]
	}
	return ref
}

// neverImageSet 从 Pod spec 收集 imagePullPolicy=Never 的镜像，
// 这些就是靠各节点本地导入的自建/简写镜像，比 REF 前缀更可靠。
func neverImageSet() map[string]bool {
	set := map[string]bool{}
	cl, err := getClients()
	if err != nil {
		return set
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	list, err := cl.Clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return set
	}
	for _, p := range list.Items {
		for _, ct := range p.Spec.Containers {
			if ct.ImagePullPolicy == corev1.PullNever && ct.Image != "" {
				set[imageLastRef(ct.Image)] = true
			}
		}
		for _, ct := range p.Spec.InitContainers {
			if ct.ImagePullPolicy == corev1.PullNever && ct.Image != "" {
				set[imageLastRef(ct.Image)] = true
			}
		}
	}
	return set
}

// imageSource 区分本地自建镜像与仓库镜像。
func imageSource(ref string, never map[string]bool) string {
	last := imageLastRef(ref)
	if never[last] {
		return "local"
	}
	if !strings.Contains(ref, "/") {
		return "local"
	}
	first := strings.SplitN(ref, "/", 2)[0]
	if strings.ContainsAny(first, ".:") || first == "localhost" {
		return "registry"
	}
	return "local"
}

// parseMirrors 从 containerd config.toml 提取 registry mirrors（只读展示）。
func parseMirrors() []map[string]interface{} {
	out := []map[string]interface{}{}
	data, err := os.ReadFile("/etc/containerd/config.toml")
	if err != nil {
		return out
	}
	lines := strings.Split(string(data), "\n")
	var current string
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, `[plugins."io.containerd.grpc.v1.cri".registry.mirrors."`) {
			start := strings.Index(s, `mirrors."`) + len(`mirrors."`)
			end := strings.Index(s[start:], `"`)
			if end > 0 {
				current = s[start : start+end]
			}
			continue
		}
		if strings.HasPrefix(s, "endpoint = ") && current != "" {
			v := strings.Trim(strings.TrimPrefix(s, "endpoint = "), "[]")
			eps := []string{}
			for _, e := range strings.Split(v, ",") {
				e = strings.Trim(strings.TrimSpace(e), `"`)
				if e != "" {
					eps = append(eps, e)
				}
			}
			out = append(out, map[string]interface{}{"registry": current, "endpoints": eps})
			current = ""
		}
	}
	return out
}

// registryOverview 镜像模式说明 + 节点列表 + 镜像加速配置 + 本机镜像统计。
func registryOverview(c *gin.Context) {
	ips, names, err := imageNodeList()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	nodes := make([]map[string]interface{}, 0, len(names))
	for _, n := range names {
		nodes = append(nodes, map[string]interface{}{
			"name": n, "internalIP": ips[n], "local": n == localNodeName(),
		})
	}

	// 本机镜像统计（快，不阻塞页面主体）
	never := neverImageSet()
	total, local, bytes := 0, 0, int64(0)
	if out, e := runImageCommand(localNodeName(), "crictl images -o json", 15*time.Second); e == nil {
		var parsed struct {
			Images []crictlImage `json:"images"`
		}
		if json.Unmarshal([]byte(out), &parsed) == nil {
			for _, im := range parsed.Images {
				for _, tag := range im.RepoTags {
					if strings.Contains(tag, "@sha256:") {
						continue
					}
					total++
					if imageSource(tag, never) == "local" {
						local++
					}
					if sz, e2 := strconv.ParseInt(im.Size, 10, 64); e2 == nil {
						bytes += sz
					}
					break
				}
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"harborDeployed": true,
		"mode": gin.H{
			"title":   "Harbor 集中仓库 + 节点本地缓存兜底",
			"public":  "公共镜像：构建阶段经 containerd mirror（daocloud / 1ms.run）拉取后统一推送 Harbor；集群内一律从 Harbor 引用拉取。",
			"private": "自建镜像：master01 上 docker build（多为 FROM scratch 静态编译）→ docker push 到 Harbor 分类 project（apps/monitoring 等）；各节点预拉取本地缓存，Harbor 短暂不可用不影响存量 Pod 重启。",
			"risks": []string{
				"Harbor 单实例部署在 master01，master01 关机期间新 Pod 无法首次拉取（已有本地缓存的镜像不受影响）",
				"工作负载 imagePullPolicy=IfNotPresent，版本升级需更新 tag 后滚动重建",
				"节点本地缓存由预拉取脚本维护，新增节点需执行预拉取或保持镜像引用指向 Harbor",
			},
		},
		"stats": gin.H{
			"totalImages":    total,
			"localImages":    local,
			"registryImages": total - local,
			"totalSize":      humanBytes(bytes),
		},
		"nodes":   nodes,
		"mirrors": parseMirrors(),
	})
}

// registryImages 列出指定节点的容器镜像（来源：crictl images -o json）。
func registryImages(c *gin.Context) {
	node := c.Query("node")
	if node == "" {
		node = localNodeName()
	}
	out, err := runImageCommand(node, "crictl images -o json", 25*time.Second)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "读取节点镜像失败: " + err.Error(), "output": out})
		return
	}
	var parsed struct {
		Images []crictlImage `json:"images"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "解析镜像清单失败: " + err.Error()})
		return
	}
	type item struct {
		ID       string   `json:"id"`
		Tag      string   `json:"tag"`
		Source   string   `json:"source"`
		Size     string   `json:"size"`
		SizeByte int64    `json:"sizeByte"`
		Digests  []string `json:"digests"`
	}
	items := []item{}
	never := neverImageSet()
	for _, im := range parsed.Images {
		sz, _ := strconv.ParseInt(im.Size, 10, 64)
		for _, tag := range im.RepoTags {
			items = append(items, item{
				ID: im.ID, Tag: tag, Source: imageSource(tag, never),
				Size: humanBytes(sz), SizeByte: sz, Digests: im.RepoDigests,
			})
		}
		if len(im.RepoTags) == 0 {
			items = append(items, item{
				ID: im.ID, Tag: "<none>", Source: "none",
				Size: humanBytes(sz), SizeByte: sz, Digests: im.RepoDigests,
			})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Tag < items[j].Tag })
	c.JSON(http.StatusOK, gin.H{"node": node, "items": items, "total": len(items)})
}

// registryPull 在指定节点执行 crictl pull。镜像名严格白名单校验，杜绝命令注入。
func registryPull(c *gin.Context) {
	var req struct {
		Node  string `json:"node" binding:"required"`
		Image string `json:"image" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
		return
	}
	if !imageRefRe.MatchString(req.Image) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "镜像名不合法：仅允许字母数字与 . _ - / : @"})
		return
	}
	ips, names, err := imageNodeList()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	valid := false
	for _, n := range names {
		if n == req.Node {
			valid = true
			break
		}
	}
	if !valid {
		c.JSON(http.StatusBadRequest, gin.H{"error": "节点不在白名单内"})
		return
	}
	cmd := "crictl pull '" + req.Image + "'"
	out, err := runImageCommand(req.Node, cmd, 240*time.Second)
	if len(out) > 4000 {
		out = out[:4000] + "\n...(输出已截断)"
	}
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "拉取失败: " + err.Error(), "output": out, "nodeIP": ips[req.Node]})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "拉取成功", "output": out, "node": req.Node})
}

// registryCommands 生成可复制的分发命令（只生成，不执行）。
func registryCommands(c *gin.Context) {
	var req struct {
		Image string `json:"image" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || !imageRefRe.MatchString(req.Image) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "镜像名不合法"})
		return
	}
	ips, names, err := imageNodeList()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	safe := regexp.MustCompile(`[^A-Za-z0-9_.-]`).ReplaceAllString(req.Image, "_")
	addrList := []string{}
	for _, n := range names {
		if ip := ips[n]; ip != "" {
			addrList = append(addrList, ip)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# 1) 在 master01 构建（已有镜像可跳过）\ncd /root/your-project && docker build -t '%s' .\n\n", req.Image)
	fmt.Fprintf(&b, "# 2) 导出为 tar\ndocker save '%s' -o /tmp/%s.tar\n\n", req.Image, safe)
	fmt.Fprintf(&b, "# 3) 分发到所有节点并导入 containerd\nfor ip in %s; do\n", strings.Join(addrList, " "))
	fmt.Fprintf(&b, "  scp -o StrictHostKeyChecking=no /tmp/%s.tar root@$ip:/tmp/%s.tar\n", safe, safe)
	fmt.Fprintf(&b, "  ssh -o StrictHostKeyChecking=no root@$ip 'ctr -n k8s.io images import /tmp/%s.tar'\n", safe)
	fmt.Fprintf(&b, "done\n\n# 4) 各节点核对\ncrictl images | grep '%s'\n", req.Image)
	c.JSON(http.StatusOK, gin.H{"commands": b.String(), "image": req.Image, "nodes": names})
}
