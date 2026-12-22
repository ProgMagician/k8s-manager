package main

// Helm 备份中心：把一个 Release 的所有关联信息做成可追溯的本地快照。
// 每次备份生成一个时间戳目录 /opt/helm-backups/<ns>/<name>/<ts>/，内含：
//   release.json     —— helm list 元信息（chart/app版本/rev/状态/更新时间）
//   status.json      —— helm status 全量对象（首次/最后部署、操作描述）
//   values-user.yaml —— helm get values（用户覆盖值）
//   values-all.yaml  —— helm get values --all（合并 chart 默认值后的完整值）
//   manifest.yaml    —— helm get manifest（渲染出的全部 K8s 资源）
//   notes.txt        —— helm get notes（部署说明）
//   history.json     —— helm history 全部发布历史
//   resources.json   —— client-go 按实例标签查到的关联 K8s 资源明细与告警事件
//   app-values.yaml  —— /opt/helm-charts/apps/<name>.yaml（本地 Chart 纳管应用的 values 源文件，存在才拷贝）
//   backup-manifest.json —— 备份清单：操作人/时间/helm与kube版本/每个文件的sha256+大小，保证可审计可校验
// 备份目录独立于 /opt/k8s-manager release 软链（CI/CD 切换不会丢），路径强制限制在根目录内防穿越。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const helmBackupRoot = "/opt/helm-backups"

func helmBackupDir() string {
	if v := os.Getenv("HELM_BACKUP_DIR"); v != "" {
		return v
	}
	return helmBackupRoot
}

// safeBackupPath 校验相对路径不逃出备份根目录
func safeBackupPath(rel string) (string, error) {
	rel = strings.TrimPrefix(rel, "/")
	if strings.Contains(rel, "..") || strings.Contains(rel, "\\") || strings.Contains(rel, ".git") {
		return "", fmt.Errorf("非法路径")
	}
	if rel == "" {
		return helmBackupDir(), nil
	}
	full := filepath.Join(helmBackupDir(), rel)
	if !strings.HasPrefix(full, helmBackupDir()+string(filepath.Separator)) {
		return "", fmt.Errorf("路径越界")
	}
	return full, nil
}

func helmFileSHA256(path string) (string, int64) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0
	}
	defer f.Close()
	h := sha256.New()
	n, _ := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n
}

// helmSnapshotRelease 对单个 release 做全量快照，返回清单（backup-manifest.json 的结构）
func helmSnapshotRelease(ns, name, operator string) (gin.H, error) {
	ts := time.Now().Format("20060102-150405")
	dir := filepath.Join(helmBackupDir(), ns, name, ts)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("创建备份目录失败: %w", err)
	}

	// 采集源数据（失败的项目记为 skipped，不阻塞整体备份）
	files := make([]gin.H, 0, 10)
	writeFile := func(fname string, content []byte, source string, skipped string) {
		full := filepath.Join(dir, fname)
		if skipped != "" {
			files = append(files, gin.H{"file": fname, "source": source, "skipped": skipped})
			return
		}
		if err := os.WriteFile(full, content, 0644); err != nil {
			files = append(files, gin.H{"file": fname, "source": source, "skipped": "写入失败: " + err.Error()})
			return
		}
		sum, size := helmFileSHA256(full)
		files = append(files, gin.H{"file": fname, "source": source, "sha256": sum, "size": size})
	}

	run := func(args ...string) ([]byte, string) {
		out, err := helmExec(30*time.Second, args...)
		if err != nil {
			return nil, err.Error()
		}
		return []byte(out), ""
	}

	// 1. helm list 元信息
	if rel := helmFindRelease(ns, name); rel != nil {
		b, _ := json.MarshalIndent(rel, "", "  ")
		writeFile("release.json", append(b, '\n'), "helm list --all -A -o json", "")
	} else {
		writeFile("release.json", nil, "helm list", "未在 helm list 中找到该 release")
	}

	// 2. helm status 全量对象
	if b, sk := run("status", name, "-n", ns, "-o", "json"); sk == "" {
		writeFile("status.json", b, "helm status -o json", "")
	} else {
		writeFile("status.json", nil, "helm status", sk)
	}

	// 3~6. values / manifest / notes / history
	if b, sk := run("get", "values", name, "-n", ns); sk == "" {
		writeFile("values-user.yaml", b, "helm get values（用户覆盖值）", "")
	} else {
		writeFile("values-user.yaml", nil, "helm get values", sk)
	}
	if b, sk := run("get", "values", name, "-n", ns, "--all"); sk == "" {
		writeFile("values-all.yaml", b, "helm get values --all（合并默认值）", "")
	} else {
		writeFile("values-all.yaml", nil, "helm get values --all", sk)
	}
	if b, sk := run("get", "manifest", name, "-n", ns); sk == "" {
		writeFile("manifest.yaml", b, "helm get manifest", "")
	} else {
		writeFile("manifest.yaml", nil, "helm get manifest", sk)
	}
	if b, sk := run("get", "notes", name, "-n", ns); sk == "" {
		writeFile("notes.txt", b, "helm get notes", "")
	} else {
		writeFile("notes.txt", nil, "helm get notes", sk)
	}
	if b, sk := run("history", name, "-n", ns, "-o", "json"); sk == "" {
		writeFile("history.json", b, "helm history -o json", "")
	} else {
		writeFile("history.json", nil, "helm history", sk)
	}

	// 7. client-go 关联 K8s 资源明细 + 告警事件
	if res := helmReleaseResources(ns, name); res != nil {
		if _, hasErr := res["error"]; !hasErr {
			b, _ := json.MarshalIndent(res, "", "  ")
			writeFile("resources.json", append(b, '\n'), "client-go 实例标签关联资源（工作负载/Pod/Service/Ingress/PVC/配置/告警事件）", "")
		} else {
			writeFile("resources.json", nil, "client-go 关联资源", fmt.Sprint(res["error"]))
		}
	}

	// 8. 本地 Chart 纳管应用的 values 源文件
	appYaml := filepath.Join(helmChartsRoot, "apps", name+".yaml")
	if data, err := os.ReadFile(appYaml); err == nil {
		writeFile("app-values.yaml", data, "/opt/helm-charts/apps/"+name+".yaml", "")
	} else {
		writeFile("app-values.yaml", nil, "/opt/helm-charts/apps/"+name+".yaml", "非本地 Chart 纳管应用，无对应 values 源文件")
	}

	// 9. helm / kube 版本信息（环境留痕）
	helmVer := ""
	if out, err := helmExec(10*time.Second, "version", "--short"); err == nil {
		helmVer = strings.TrimSpace(out)
	}

	// 清单
	manifest := gin.H{
		"kind":       "helm-release-backup",
		"version":    1,
		"namespace":  ns,
		"release":    name,
		"operator":   operator,
		"created_at": time.Now().Format("2006-01-02 15:04:05"),
		"helm":       helmVer,
		"files":      files,
	}
	if rel := helmFindRelease(ns, name); rel != nil {
		manifest["chart"] = rel["chart"]
		manifest["app_version"] = rel["app_version"]
		manifest["revision"] = rel["revision"]
		manifest["status"] = rel["status"]
		manifest["updated"] = rel["updated"]
	}
	mb, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "backup-manifest.json"), append(mb, '\n'), 0644); err != nil {
		return nil, fmt.Errorf("写入备份清单失败: %w", err)
	}
	manifest["path"] = strings.TrimPrefix(strings.TrimPrefix(dir, helmBackupDir()), "/")
	return manifest, nil
}

// helmBackupCreate POST /api/helm/releases/:namespace/:name/backup —— 单个 release 立即备份
func helmBackupCreate(c *gin.Context) {
	ns, name := c.Param("namespace"), c.Param("name")
	if !validK8sName(ns) || !validK8sName(name) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "非法名称"})
		return
	}
	operator := c.GetString("username")
	manifest, err := helmSnapshotRelease(ns, name, operator)
	if err != nil {
		recordAudit(c, "Helm 备份", ns+"/"+name, "失败: "+err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	recordAudit(c, "Helm 备份", ns+"/"+name, fmt.Sprintf("备份成功 %s，共 %d 个文件，操作人 %s",
		manifest["path"], len(manifest["files"].([]gin.H)), operator))
	c.JSON(http.StatusOK, gin.H{"ok": true, "manifest": manifest, "message": "备份完成，共 " + fmt.Sprint(len(manifest["files"].([]gin.H))) + " 个文件"})
}

// helmBackupAll POST /api/helm/backup-all —— 全量备份（逐个 release 顺序执行，返回逐项结果）
func helmBackupAll(c *gin.Context) {
	out, err := helmExec(20*time.Second, "list", "--all", "-A", "-o", "json")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	var releases []map[string]interface{}
	if json.Unmarshal([]byte(out), &releases) != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "解析 helm list 输出失败"})
		return
	}
	operator := c.GetString("username")
	results := make([]gin.H, 0, len(releases))
	okCount, failCount := 0, 0
	for _, r := range releases {
		ns := fmt.Sprint(r["namespace"])
		name := fmt.Sprint(r["name"])
		manifest, err := helmSnapshotRelease(ns, name, operator)
		item := gin.H{"namespace": ns, "name": name, "chart": r["chart"], "status": r["status"]}
		if err != nil {
			item["ok"] = false
			item["error"] = err.Error()
			failCount++
		} else {
			item["ok"] = true
			item["path"] = manifest["path"]
			item["files"] = len(manifest["files"].([]gin.H))
			okCount++
		}
		results = append(results, item)
	}
	recordAudit(c, "Helm 全量备份", "", fmt.Sprintf("共 %d 个 release：成功 %d，失败 %d，操作人 %s", len(releases), okCount, failCount, operator))
	c.JSON(http.StatusOK, gin.H{
		"ok": true, "total": len(releases), "success": okCount, "failed": failCount,
		"results": results,
		"message": fmt.Sprintf("全量备份完成：共 %d 个 release，成功 %d，失败 %d", len(releases), okCount, failCount),
	})
}

// helmBackupList GET /api/helm/backups —— 遍历备份根目录，按 release 分组返回全部快照
func helmBackupList(c *gin.Context) {
	root := helmBackupDir()
	type snap struct {
		Path      string   `json:"path"`
		Operator  string   `json:"operator"`
		CreatedAt string   `json:"created_at"`
		Revision  string   `json:"revision"`
		Chart     string   `json:"chart"`
		AppVer    string   `json:"app_version"`
		Status    string   `json:"status"`
		Files     int      `json:"files"`
		Size      int64    `json:"size"`
		FileNames []string `json:"file_names"`
	}
	type relGroup struct {
		Namespace string `json:"namespace"`
		Name      string `json:"name"`
		Snaps     []snap `json:"snaps"`
		TotalSize int64  `json:"total_size"`
	}
	groups := make([]relGroup, 0)
	if _, err := os.Stat(root); os.IsNotExist(err) {
		c.JSON(http.StatusOK, gin.H{"root": root, "groups": groups})
		return
	}
	nsEntries, _ := os.ReadDir(root)
	for _, ne := range nsEntries {
		if !ne.IsDir() {
			continue
		}
		nameEntries, _ := os.ReadDir(filepath.Join(root, ne.Name()))
		for _, ne2 := range nameEntries {
			if !ne2.IsDir() {
				continue
			}
			g := relGroup{Namespace: ne.Name(), Name: ne2.Name()}
			tsEntries, _ := os.ReadDir(filepath.Join(root, ne.Name(), ne2.Name()))
			// 时间戳目录倒序（最新在前）
			sort.Slice(tsEntries, func(i, j int) bool { return tsEntries[i].Name() > tsEntries[j].Name() })
			for _, te := range tsEntries {
				if !te.IsDir() {
					continue
				}
				sdir := filepath.Join(root, ne.Name(), ne2.Name(), te.Name())
				s := snap{Path: ne.Name() + "/" + ne2.Name() + "/" + te.Name(), FileNames: []string{}}
				if mb, err := os.ReadFile(filepath.Join(sdir, "backup-manifest.json")); err == nil {
					var m map[string]interface{}
					if json.Unmarshal(mb, &m) == nil {
						s.Operator, _ = m["operator"].(string)
						s.CreatedAt, _ = m["created_at"].(string)
						if v, ok := m["revision"]; ok && v != nil {
							s.Revision = fmt.Sprint(v)
						}
						s.Chart, _ = m["chart"].(string)
						s.AppVer, _ = m["app_version"].(string)
						s.Status, _ = m["status"].(string)
					}
				}
				entries, _ := os.ReadDir(sdir)
				for _, fe := range entries {
					if fe.IsDir() {
						continue
					}
					if info, err := fe.Info(); err == nil {
						s.Size += info.Size()
					}
					if fe.Name() != "backup-manifest.json" {
						s.FileNames = append(s.FileNames, fe.Name())
					}
				}
				s.Files = len(s.FileNames)
				g.TotalSize += s.Size
				g.Snaps = append(g.Snaps, s)
			}
			if len(g.Snaps) > 0 {
				groups = append(groups, g)
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"root": root, "groups": groups})
}

// helmBackupFile GET /api/helm/backups/file?path=ns/name/ts/file —— 查看备份文件内容
func helmBackupFile(c *gin.Context) {
	full, err := safeBackupPath(c.Query("path"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	info, err := os.Stat(full)
	if err != nil || info.IsDir() {
		c.JSON(http.StatusNotFound, gin.H{"error": "文件不存在"})
		return
	}
	if info.Size() > 4<<20 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "文件超过 4MB，请下载查看"})
		return
	}
	data, err := os.ReadFile(full)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"path": c.Query("path"), "content": string(data), "size": info.Size(),
		"mtime": info.ModTime().Format("2006-01-02 15:04:05")})
}

// helmBackupDownload GET /api/helm/backups/download?path=ns/name[/ts] —— 打包 tar.gz 下载（可下单个快照或某 release 全部快照）
func helmBackupDownload(c *gin.Context) {
	rel := c.Query("path")
	full, err := safeBackupPath(rel)
	if err != nil || full == helmBackupDir() {
		c.JSON(http.StatusBadRequest, gin.H{"error": "非法路径"})
		return
	}
	if info, err := os.Stat(full); err != nil || !info.IsDir() {
		c.JSON(http.StatusNotFound, gin.H{"error": "目录不存在"})
		return
	}
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("helm-backup-%d.tar.gz", time.Now().UnixNano()))
	defer os.Remove(tmp)
	if out, err := exec.Command("tar", "-czf", tmp, "-C", helmBackupDir(), rel).CombinedOutput(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "打包失败: " + truncateStr(string(out), 200)})
		return
	}
	f, err := os.Open(tmp)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer f.Close()
	st, _ := f.Stat()
	c.Header("Content-Disposition", "attachment; filename=\"helm-backup-"+strings.ReplaceAll(rel, "/", "-")+".tar.gz\"")
	c.DataFromReader(http.StatusOK, st.Size(), "application/gzip", f, nil)
}

// helmBackupDelete DELETE /api/helm/backups?path=ns/name[/ts] body: {confirm: "<release名>"} —— 删除快照
func helmBackupDelete(c *gin.Context) {
	rel := c.Query("path")
	full, err := safeBackupPath(rel)
	if err != nil || full == helmBackupDir() {
		c.JSON(http.StatusBadRequest, gin.H{"error": "非法路径"})
		return
	}
	// 安全阀：只允许删到时间戳目录或 release 目录层级，且必须输入 release 名确认
	parts := strings.Split(strings.Trim(rel, "/"), "/")
	if len(parts) < 2 || !validK8sName(parts[1]) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "路径层级不合法"})
		return
	}
	var body struct {
		Confirm string `json:"confirm" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Confirm != parts[1] {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请在 confirm 中填写 release 名称以确认删除"})
		return
	}
	if err := os.RemoveAll(full); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	recordAudit(c, "Helm 备份删除", rel, "操作人 " + c.GetString("username"))
	c.JSON(http.StatusOK, gin.H{"ok": true, "message": "已删除 " + rel})
}

// ---------- 定时备份状态 ----------

// helmBackupStatus GET /api/helm/backup-status —— 定时备份运行状态与统计
// 读取 /opt/cluster-backups/helm/daily 下的 LAST_SUCCESS / LAST_BACKUP_FAILED /
// all-releases-*.json / backup.log，让页面能看到"是否有定时备份、最近一次结果、异地副本"。
func helmBackupStatus(c *gin.Context) {
	daily := "/opt/cluster-backups/helm/daily"
	if v := os.Getenv("HELM_CLUSTER_BACKUP"); v != "" {
		daily = filepath.Join(v, "daily")
	}
	remoteDir := "/opt/cluster-backups/helm-remote"
	if v := os.Getenv("HELM_REMOTE_DIR"); v != "" {
		remoteDir = v
	}

	res := gin.H{
		"enabled":        false,
		"lastSuccess":    nil,
		"lastFailed":     nil,
		"lastSummary":    nil,
		"recentBatches":  make([]interface{}, 0),
		"recentLogs":     make([]string, 0),
		"remoteHosts":    make([]string, 0),
		"backupRoot":     helmBackupDir(),
		"chartsRepoRoot": filepath.Join(filepath.Dir(daily), "charts-repo"),
	}

	// 1. 成功/失败标记
	if b, err := os.ReadFile(filepath.Join(daily, "LAST_SUCCESS")); err == nil {
		var m map[string]interface{}
		if json.Unmarshal(b, &m) == nil {
			res["lastSuccess"] = m
			res["enabled"] = true
		}
	}
	if b, err := os.ReadFile(filepath.Join(daily, "LAST_BACKUP_FAILED")); err == nil {
		res["lastFailed"] = strings.TrimSpace(string(b))
	}

	// 2. 最近 8 个批次汇总（all-releases-*.json，按文件名倒序）
	matches, _ := filepath.Glob(filepath.Join(daily, "all-releases-*.json"))
	sort.Sort(sort.Reverse(sort.StringSlice(matches)))
	batches := make([]interface{}, 0, 8)
	for i, p := range matches {
		if i >= 8 {
			break
		}
		if b, err := os.ReadFile(p); err == nil {
			var m map[string]interface{}
			if json.Unmarshal(b, &m) == nil {
				batches = append(batches, m)
			}
		}
	}
	res["recentBatches"] = batches

	// 3. 最近日志（backup.log 末 30 行）
	if b, err := os.ReadFile(filepath.Join(daily, "backup.log")); err == nil {
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		start := len(lines) - 30
		if start < 0 {
			start = 0
		}
		res["recentLogs"] = lines[start:]
	}

	// 4. 异地副本：检查配置的远端主机目录下是否有备份快照（本机可读挂载时）
	if entries, err := os.ReadDir(remoteDir); err == nil {
		dirs := make([]string, 0)
		for _, e := range entries {
			if e.IsDir() {
				dirs = append(dirs, e.Name())
			}
		}
		res["remoteHosts"] = dirs
	}
	// 远端主机列表从 LAST_SUCCESS 里带出，供页面展示目标
	if m, ok := res["lastSuccess"].(map[string]interface{}); ok {
		if hosts, ok := m["remote_hosts"].([]interface{}); ok {
			res["remoteHosts"] = hosts
		}
	}

	c.JSON(http.StatusOK, res)
}
