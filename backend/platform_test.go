package main

// 平台管理新增能力的轻量回归：角色权限、令牌兼容、密码哈希、审计写入。
// 这些测试不依赖集群，可在任何机器上快速跑。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

func TestUserRolesAndPasswordHash(t *testing.T) {
	if !validRole("admin") || !validRole("operator") || !validRole("viewer") {
		t.Fatal("三种内置角色都应合法")
	}
	if validRole("superadmin") {
		t.Fatal("非法角色应被拒绝")
	}
	const testOnlyPass = "Unit-Test-Only-Pass-2026"
	hash, err := hashPassword(testOnlyPass)
	if err != nil {
		t.Fatal(err)
	}
	if !checkPassword(hash, testOnlyPass) || checkPassword(hash, "wrong") {
		t.Fatal("bcrypt 密码校验不正确")
	}
}

func TestParseIdentityLegacyAndNewToken(t *testing.T) {
	now := time.Now()
	legacy, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": "old-admin", "exp": now.Add(time.Minute).Unix(),
	}).SignedString(jwtSecret)
	if err != nil {
		t.Fatal(err)
	}
	id, err := parseIdentity(legacy)
	if err != nil || !id.Legacy || id.Role != "admin" {
		t.Fatalf("旧令牌应按管理员兼容: %+v %v", id, err)
	}

	newToken, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": "viewer1", "role": "viewer", "exp": now.Add(time.Minute).Unix(),
	}).SignedString(jwtSecret)
	if err != nil {
		t.Fatal(err)
	}
	id, err = parseIdentity(newToken)
	if err != nil || id.Legacy || id.Role != "viewer" {
		t.Fatalf("新令牌应携带角色: %+v %v", id, err)
	}
}

func TestRBACMiddlewareBlocksWriteAndAdminRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	newEngine := func(role string) *gin.Engine {
		r := gin.New()
		r.Use(func(c *gin.Context) {
			c.Set("username", "tester")
			c.Set("role", role)
			c.Next()
		}, RBACMiddleware())
		r.GET("/api/users", func(c *gin.Context) { c.String(200, "ok") })
		r.POST("/api/resources", func(c *gin.Context) { c.String(200, "ok") })
		r.GET("/api/settings", func(c *gin.Context) { c.String(200, "ok") })
		return r
	}
	cases := []struct {
		role, method, path string
		want               int
	}{
		{"viewer", "GET", "/api/users", 200},
		{"viewer", "POST", "/api/resources", 403},
		{"operator", "POST", "/api/resources", 200},
		{"operator", "GET", "/api/users", 403},
		{"operator", "GET", "/api/settings", 403},
		{"admin", "GET", "/api/settings", 200},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		w := httptest.NewRecorder()
		newEngine(tc.role).ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Errorf("role=%s %s %s: 得到 %d，期望 %d", tc.role, tc.method, tc.path, w.Code, tc.want)
		}
	}
}

func TestAuditRecord(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")
	t.Setenv("K8M_AUDIT_FILE", path)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/api/demo", func(c *gin.Context) {
		c.Set("username", "alice")
		c.Set("role", "operator")
		recordAudit(c, "创建/执行", "demo", "")
		c.Status(http.StatusOK)
	})
	req := httptest.NewRequest("POST", "/api/demo", strings.NewReader("password=secret"))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var entry AuditEntry
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(data))), &entry); err != nil {
		t.Fatal(err)
	}
	if entry.Username != "alice" || entry.Role != "operator" || entry.Target != "demo" {
		t.Fatalf("审计内容不正确: %+v", entry)
	}
	if strings.Contains(string(data), "secret") {
		t.Fatal("审计文件不应记录请求体中的密码")
	}
}
