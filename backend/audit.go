package main

// 本文件实现平台操作审计：谁、在什么时间、从哪个 IP、对什么对象做了什么。
// 审计只记录请求元数据，不记录请求体，避免把密码、Secret、Token 写进日志。

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// AuditEntry 是一条审计记录，按行追加到 JSONL 文件。
type AuditEntry struct {
	Time     string `json:"time"`
	Username string `json:"username"`
	Role     string `json:"role"`
	Action   string `json:"action"`
	Target   string `json:"target"`
	Method   string `json:"method"`
	Path     string `json:"path"`
	IP       string `json:"ip"`
	Status   int    `json:"status"`
	Detail   string `json:"detail"`
}

var auditMu sync.Mutex

// auditFilePath 返回审计文件路径；服务器固定在 /opt/k8s-manager，本地开发退到临时目录。
func auditFilePath() string {
	path := os.Getenv("K8M_AUDIT_FILE")
	if path != "" {
		return path
	}
	path = "/opt/k8s-manager/audit.jsonl"
	if _, err := os.Stat(filepath.Dir(path)); err != nil {
		return filepath.Join(os.TempDir(), "k8s-manager-audit.jsonl")
	}
	return path
}

// recordAudit 追加一条审计记录。写失败只打日志，不影响主业务流程。
func recordAudit(c *gin.Context, action, target, detail string) {
	entry := AuditEntry{
		Time:     time.Now().Format(time.RFC3339),
		Username: c.GetString("username"),
		Role:     c.GetString("role"),
		Action:   action,
		Target:   target,
		Method:   c.Request.Method,
		Path:     c.Request.URL.Path,
		IP:       c.ClientIP(),
		Detail:   detail,
	}
	if c.Writer != nil && c.Writer.Status() > 0 {
		entry.Status = c.Writer.Status()
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return
	}
	path := auditFilePath()
	auditMu.Lock()
	defer auditMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		fmt.Printf("审计目录创建失败: %v\n", err)
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		fmt.Printf("审计文件打开失败: %v\n", err)
		return
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		fmt.Printf("审计写入失败: %v\n", err)
	}
}

// auditAction 根据 HTTP 方法与路径生成可读动作。
func auditAction(method, path string) string {
	switch method {
	case http.MethodPost:
		return "创建/执行"
	case http.MethodPut:
		return "更新"
	case http.MethodDelete:
		return "删除"
	default:
		return method
	}
}

// AuditMiddleware 记录所有成功的写操作（POST/PUT/DELETE）。
// 必须挂在 AuthMiddleware 之后，才能拿到用户名和角色。
func AuditMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		method := c.Request.Method
		isWrite := method == http.MethodPost || method == http.MethodPut || method == http.MethodDelete
		c.Next()
		if !isWrite || c.Writer.Status() >= http.StatusBadRequest {
			return
		}
		// 用户管理 handler 会写更详细的审计（含角色变更），这里不再重复记录。
		// 监控处置 handler 同样会写带备注的详细审计，避免一条操作出现两条记录。
		if strings.HasPrefix(c.Request.URL.Path, "/api/users") ||
			strings.HasPrefix(c.Request.URL.Path, "/api/monitor/handle") ||
			strings.HasPrefix(c.Request.URL.Path, "/api/monitor/templates") {
			return
		}
		target := c.Param("name")
		if target == "" {
			target = c.Param("username")
		}
		if target == "" {
			parts := strings.Split(strings.Trim(c.Request.URL.Path, "/"), "/")
			if len(parts) > 1 {
				target = parts[len(parts)-1]
			}
		}
		recordAudit(c, auditAction(method, c.Request.URL.Path), target, "")
	}
}

// auditListHandler GET /api/audit
// 支持 username/action/q 过滤，limit 默认 200、最大 1000。
func auditListHandler(c *gin.Context) {
	if !requireAdminOrOperator(c) {
		return
	}
	limit := 200
	if v := c.Query("limit"); v != "" {
		var n int
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 1000 {
		limit = 1000
	}
	path := auditFilePath()
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		c.JSON(http.StatusOK, gin.H{"items": []AuditEntry{}, "total": 0, "file": path})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer file.Close()

	usernameFilter := c.Query("username")
	actionFilter := c.Query("action")
	q := strings.ToLower(c.Query("q"))
	items := make([]AuditEntry, 0)
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var e AuditEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			continue
		}
		if usernameFilter != "" && e.Username != usernameFilter {
			continue
		}
		if actionFilter != "" && e.Action != actionFilter {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(e.Target+e.Path+e.Detail+e.Username), q) {
			continue
		}
		items = append(items, e)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Time > items[j].Time })
	total := len(items)
	if len(items) > limit {
		items = items[:limit]
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": total, "file": path})
}

// requireAdminOrOperator 审计日志允许管理员和运维查看，只读账号不能看。
func requireAdminOrOperator(c *gin.Context) bool {
	role := currentRole(c)
	if role != "admin" && role != "operator" {
		c.JSON(http.StatusForbidden, gin.H{"error": "当前角色无权查看审计日志"})
		return false
	}
	return true
}
