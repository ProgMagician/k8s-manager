package main

// Harbor 镜像仓库集成：健康检查、统计、项目/仓库/制品查询、节点拉取。
// 地址与凭据通过环境变量覆盖：HARBOR_URL / HARBOR_USER / HARBOR_PASSWORD / HARBOR_PASS_FILE。
// 凭据仅由后端注入请求，不在前端或日志中回显。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

func harborBase() string {
	if v := os.Getenv("HARBOR_URL"); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "http://192.0.2.10:18002"
}

func harborUser() string {
	return os.Getenv("HARBOR_USER")
}

func harborPassword() string {
	if v := os.Getenv("HARBOR_PASSWORD"); v != "" {
		return v
	}
	// 可选：从环境变量指定的密码文件读取，便于配合密钥管理或 Docker Secret
	if f := os.Getenv("HARBOR_PASS_FILE"); f != "" {
		if data, err := os.ReadFile(f); err == nil {
			return strings.TrimSpace(string(data))
		}
	}
	return ""
}

// harborGetJSON 以 Basic Auth 请求 Harbor API 并解析 JSON。
func harborGetJSON(path string, timeout time.Duration, result interface{}) error {
	req, err := http.NewRequest("GET", harborBase()+path, nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(harborUser(), harborPassword())
	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("harbor api %s => %d: %s", path, resp.StatusCode, truncateStr(string(body), 200))
	}
	return json.Unmarshal(body, result)
}

func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// harborHealth Harbor 健康状态。
func harborHealth(c *gin.Context) {
	var parsed struct {
		Status string `json:"status"`
	}
	if err := harborGetJSON("/api/v2.0/health", 8*time.Second, &parsed); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"healthy": false, "error": err.Error(), "url": harborBase()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"healthy": parsed.Status == "healthy",
		"status":  parsed.Status,
		"url":     harborBase(),
	})
}

// harborStats 项目/仓库/制品/存储统计。
// Harbor v2 statistics API 没有 total_artifact_count/total_storage_size 字段：
// 制品数需按 project 汇总各仓库 artifact_count；存储占用取 statistics.storage.total。
func harborStats(c *gin.Context) {
	var parsed struct {
		TotalStorage      int64 `json:"total_storage_consumption"` // Harbor v2 真实字段（storage.total 恒为 0）
		TotalProjectCount int   `json:"total_project_count"`
		TotalRepoCount    int   `json:"total_repo_count"`
	}
	if err := harborGetJSON("/api/v2.0/statistics", 10*time.Second, &parsed); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	// 逐 project 汇总制品数（仓库列表自带 artifact_count，无需逐仓库再查）
	var prj []struct {
		Name string `json:"name"`
	}
	if err := harborGetJSON("/api/v2.0/projects?page_size=100", 10*time.Second, &prj); err == nil {
		var wg sync.WaitGroup
		var mu sync.Mutex
		artifacts, repos := 0, 0
		sem := make(chan struct{}, 5) // 并发上限，避免打满 Harbor
		for _, p := range prj {
			wg.Add(1)
			go func(name string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				var list []struct {
					ArtifactCount int `json:"artifact_count"`
				}
				path := fmt.Sprintf("/api/v2.0/projects/%s/repositories?page_size=100", url.PathEscape(name))
				if err := harborGetJSON(path, 15*time.Second, &list); err == nil {
					mu.Lock()
					repos += len(list)
					for _, r := range list {
						artifacts += r.ArtifactCount
					}
					mu.Unlock()
				}
			}(p.Name)
		}
		wg.Wait()
		c.JSON(http.StatusOK, gin.H{
			"projects":     parsed.TotalProjectCount,
			"repos":        repos,
			"artifacts":    artifacts,
			"storageSize":  humanBytes(parsed.TotalStorage),
			"storageBytes": parsed.TotalStorage,
			"url":          harborBase(),
		})
		return
	}
	// project 列表失败时退化为基础统计（制品数缺失）
	c.JSON(http.StatusOK, gin.H{
		"projects":     parsed.TotalProjectCount,
		"repos":        parsed.TotalRepoCount,
		"artifacts":    nil,
		"storageSize":  humanBytes(parsed.TotalStorage),
		"storageBytes": parsed.TotalStorage,
		"url":          harborBase(),
	})
}

// harborProjects 分类 project 清单（k8s-base / monitoring / elk / polardbx / devops / infra / apps / base）。
func harborProjects(c *gin.Context) {
	var parsed []struct {
		Name      string `json:"name"`
		RepoCount int    `json:"repo_count"`
		Metadata  struct {
			Public string `json:"public"`
		} `json:"metadata"`
	}
	if err := harborGetJSON("/api/v2.0/projects?page_size=100", 10*time.Second, &parsed); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	items := make([]map[string]interface{}, 0, len(parsed))
	for _, p := range parsed {
		if p.Name == "library" {
			continue // Harbor 默认空项目，不展示
		}
		items = append(items, map[string]interface{}{
			"name": p.Name, "repoCount": p.RepoCount, "public": p.Metadata.Public == "true",
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i]["name"].(string) < items[j]["name"].(string) })
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items)})
}

// harborRepos 指定 project 的仓库列表（含拉取次数与制品数）。
func harborRepos(c *gin.Context) {
	project := c.Query("project")
	if project == "" || !imageRefRe.MatchString(project) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "project 参数缺失或不合法"})
		return
	}
	var parsed []struct {
		Name          string `json:"name"`
		ArtifactCount int    `json:"artifact_count"`
		PullCount     int64  `json:"pull_count"`
		UpdateTime    string `json:"update_time"`
	}
	if err := harborGetJSON("/api/v2.0/projects/"+url.PathEscape(project)+"/repositories?page_size=100", 15*time.Second, &parsed); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	items := make([]map[string]interface{}, 0, len(parsed))
	for _, r := range parsed {
		// 仓库名形如 monitoring/prometheus/prometheus，展示时去掉 project 前缀
		show := r.Name
		if strings.HasPrefix(show, project+"/") {
			show = show[len(project)+1:]
		}
		items = append(items, map[string]interface{}{
			"name": show, "fullName": r.Name, "artifactCount": r.ArtifactCount,
			"pullCount": r.PullCount, "updateTime": r.UpdateTime,
		})
	}
	c.JSON(http.StatusOK, gin.H{"project": project, "items": items, "total": len(items)})
}

// harborArtifacts 指定仓库的制品（tag、digest、大小、推送时间）。
func harborArtifacts(c *gin.Context) {
	project := c.Query("project")
	repo := c.Query("repo")
	if project == "" || repo == "" || !imageRefRe.MatchString(project) || !imageRefRe.MatchString(repo) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "project/repo 参数缺失或不合法"})
		return
	}
	// Harbor artifacts 接口的仓库名不含 project 前缀；
	// 兼容前端传入 fullName（如 apps/prom-guardian），此处统一剥掉前缀，避免拼出 apps/apps/xxx 404
	if p := project + "/"; strings.HasPrefix(repo, p) {
		repo = repo[len(p):]
	}
	// Harbor API 的嵌套仓库名需双重 PathEscape（%2F 需以 %252F 到达 core，
	// 经 nginx/core 第一轮解码后仍保留 %2F，路由按单段参数匹配后再还原斜杠）
	esc := url.PathEscape(url.PathEscape(repo))
	path := fmt.Sprintf("/api/v2.0/projects/%s/repositories/%s/artifacts?with_tag=true&page_size=100",
		url.PathEscape(project), esc)
	var parsed []struct {
		Digest    string `json:"digest"`
		Size      int64  `json:"size"`
		PushTime  string `json:"push_time"`
		PullCount int64  `json:"pull_count"`
		Tags      []struct {
			Name string `json:"name"`
		} `json:"tags"`
	}
	if err := harborGetJSON(path, 15*time.Second, &parsed); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	items := make([]map[string]interface{}, 0, len(parsed))
	for _, a := range parsed {
		tags := make([]string, 0, len(a.Tags))
		for _, t := range a.Tags {
			tags = append(tags, t.Name)
		}
		items = append(items, map[string]interface{}{
			"digest": truncateStr(strings.TrimPrefix(a.Digest, "sha256:"), 12),
			"tags":   tags, "size": humanBytes(a.Size), "sizeByte": a.Size,
			"pushTime": a.PushTime, "pullCount": a.PullCount,
		})
	}
	c.JSON(http.StatusOK, gin.H{"project": project, "repo": repo, "items": items, "total": len(items)})
}
