package main

// 本文件实现平台级「用户 + 角色 + 权限」能力。
// 原平台只有一个 admin（环境变量），没有用户表也无法区分只读/运维/管理员。
// 这里用 JSON 文件做轻量持久化（与项目现有的备份策略、知识库文件保持一致），
// 密码使用 bcrypt 加盐哈希，不明文保存。

import (
	"crypto/rand"
	"encoding/hex"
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
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

// platformUser 是持久化到 users.json 的用户记录。
type platformUser struct {
	Username     string `json:"username"`
	PasswordHash string `json:"passwordHash"`
	Role         string `json:"role"`
	DisplayName  string `json:"displayName"`
	Enabled      bool   `json:"enabled"`
	CreatedAt    string `json:"createdAt"`
	UpdatedAt    string `json:"updatedAt"`
}

// publicUser 是返回给前端的安全视图，绝不包含 passwordHash。
type publicUser struct {
	Username    string `json:"username"`
	Role        string `json:"role"`
	DisplayName string `json:"displayName"`
	Enabled     bool   `json:"enabled"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
}

// roleInfo 描述一个角色的权限范围，供前端「用户角色管理」展示。
type roleInfo struct {
	Role        string   `json:"role"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Permissions []string `json:"permissions"`
}

// rolesCatalog 明确三种角色的边界，避免"角色"只是一个字符串。
var rolesCatalog = []roleInfo{
	{
		Role: "admin", Name: "平台管理员",
		Description: "拥有全部权限，包括用户管理、审计查看、平台设置与高危操作。",
		Permissions: []string{"查看全部页面", "创建/修改/删除资源", "管理用户与角色", "查看审计日志", "修改平台设置"},
	},
	{
		Role: "operator", Name: "运维工程师",
		Description: "负责日常运维，可以操作集群资源，但不能管理用户与平台设置。",
		Permissions: []string{"查看全部页面", "创建/修改/删除资源", "查看审计日志"},
	},
	{
		Role: "viewer", Name: "只读观察员",
		Description: "只能查看，不能执行任何写操作，适合审计、值班观摩与汇报场景。",
		Permissions: []string{"查看全部页面"},
	},
}

// userStore 用读写锁保护内存中的用户表，文件写入采用临时文件 + rename。
type userStore struct {
	mu    sync.RWMutex
	path  string
	users map[string]*platformUser
}

var users = &userStore{users: map[string]*platformUser{}}

// init 保证测试、命令行工具与正式进程都能拿到同一份用户表。
// auth.go 的 init 会先设置 adminUser/adminPass，这里再初始化用户文件。
func init() { initUserStore() }

// initUserStore 在进程启动时加载用户文件；不存在则用环境变量里的 admin 账号初始化。
func initUserStore() {
	path := os.Getenv("K8M_USERS_FILE")
	if path == "" {
		path = "/opt/k8s-manager/users.json"
		// 本地开发/测试机通常没有 /opt/k8s-manager，自动退到临时目录，
		// 避免因为写文件失败导致平台起不来。
		if _, err := os.Stat(filepath.Dir(path)); err != nil {
			path = filepath.Join(os.TempDir(), "k8s-manager-users.json")
		}
	}
	users.path = path
	if err := users.load(); err != nil {
		panic("用户数据初始化失败: " + err.Error())
	}
}

// load 读取用户文件；首次运行时创建默认管理员。
func (s *userStore) load() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		name := os.Getenv("ADMIN_USER")
		if name == "" {
			name = "admin"
		}
		// 复用 auth.go 初始化的 adminPass：优先环境变量，未设置时为本次启动随机生成
		hash, e := bcrypt.GenerateFromPassword([]byte(adminPass), bcrypt.DefaultCost)
		if e != nil {
			return e
		}
		now := time.Now().Format(time.RFC3339)
		s.users[name] = &platformUser{
			Username: name, PasswordHash: string(hash), Role: "admin",
			DisplayName: "平台管理员", Enabled: true, CreatedAt: now, UpdatedAt: now,
		}
		return s.saveLocked()
	}
	if err != nil {
		return err
	}
	var list []*platformUser
	if err := json.Unmarshal(data, &list); err != nil {
		return fmt.Errorf("解析用户文件失败: %w", err)
	}
	for _, u := range list {
		if u == nil || u.Username == "" {
			continue
		}
		if u.Role == "" {
			u.Role = "viewer"
		}
		s.users[u.Username] = u
	}
	return nil
}

// saveLocked 调用方必须已持有写锁。
func (s *userStore) saveLocked() error {
	list := make([]*platformUser, 0, len(s.users))
	for _, u := range s.users {
		list = append(list, u)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Username < list[j].Username })
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// hashPassword 生成 bcrypt 哈希。
func hashPassword(pass string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.DefaultCost)
	return string(b), err
}

// checkPassword 校验明文密码与哈希是否匹配。
func checkPassword(hash, pass string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pass)) == nil
}

// randomToken 生成随机令牌，用于重置密码后的临时口令。
func randomToken(bytes int) string {
	b := make([]byte, bytes)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// validRole 判断角色是否合法。
func validRole(role string) bool {
	for _, r := range rolesCatalog {
		if r.Role == role {
			return true
		}
	}
	return false
}

// identity 是 JWT 中的身份信息，供权限判断使用。
type identity struct {
	Username    string
	Role        string
	DisplayName string
	Legacy      bool // 旧版令牌没有 role 字段，按原管理员行为兼容到过期
}

// issueToken 签发带角色信息的 JWT。
func issueToken(u *platformUser) (string, error) {
	now := time.Now()
	claims := jwt.MapClaims{
		"sub":  u.Username,
		"role": u.Role,
		"name": u.DisplayName,
		"iss":  "k8s-manager",
		"iat":  now.Unix(),
		"exp":  now.Add(8 * time.Hour).Unix(),
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(jwtSecret)
}

// parseIdentity 解析 JWT，返回用户名 + 角色；旧令牌没有 role 时按 viewer 处理。
func parseIdentity(tokenStr string) (identity, error) {
	token, err := jwt.Parse(tokenStr, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, jwt.ErrSignatureInvalid
		}
		return jwtSecret, nil
	})
	if err != nil || !token.Valid {
		return identity{}, fmt.Errorf("令牌无效或已过期")
	}
	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return identity{}, fmt.Errorf("令牌格式错误")
	}
	sub, _ := claims["sub"].(string)
	if sub == "" {
		return identity{}, fmt.Errorf("令牌缺少用户标识")
	}
	role, ok := claims["role"].(string)
	legacy := !ok || role == ""
	if legacy {
		// 升级前的令牌只有 sub 字段，那时平台只有管理员一个账号，
		// 因此按 admin 兼容到令牌自然过期，避免升级瞬间把运维踢下线。
		role = "admin"
	}
	name, _ := claims["name"].(string)
	return identity{Username: sub, Role: role, DisplayName: name, Legacy: legacy}, nil
}

// listPublicUsers 返回用户列表（不含密码哈希）。
func listPublicUsers() []publicUser {
	users.mu.RLock()
	defer users.mu.RUnlock()
	list := make([]publicUser, 0, len(users.users))
	for _, u := range users.users {
		list = append(list, publicUser{
			Username: u.Username, Role: u.Role, DisplayName: u.DisplayName,
			Enabled: u.Enabled, CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt,
		})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Username < list[j].Username })
	return list
}

// userCount 返回用户数，供平台总览使用。
func userCount() int {
	users.mu.RLock()
	defer users.mu.RUnlock()
	return len(users.users)
}

// currentRole 从 Gin 上下文读当前用户角色。
func currentRole(c *gin.Context) string {
	role := c.GetString("role")
	if role == "" {
		return "viewer"
	}
	return role
}

// requireAdmin 用户管理、平台设置等敏感接口要求管理员。
func requireAdmin(c *gin.Context) bool {
	if currentRole(c) != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "仅平台管理员可执行此操作"})
		return false
	}
	return true
}

// RBACMiddleware 在 AuthMiddleware 之后运行，做粗粒度角色校验。
// 细粒度校验仍在各 handler 内用 requireAdmin 复核，避免只靠前端隐藏菜单。
func RBACMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		role := currentRole(c)
		path := c.Request.URL.Path
		method := c.Request.Method
		if role == "viewer" && method != http.MethodGet && method != http.MethodHead {
			c.JSON(http.StatusForbidden, gin.H{"error": "只读账号不能执行写操作"})
			c.Abort()
			return
		}
		if role == "operator" {
			// 用户、角色、平台设置属于管理员专属；审计日志允许运维查看。
			if strings.HasPrefix(path, "/api/users") || strings.HasPrefix(path, "/api/settings") {
				c.JSON(http.StatusForbidden, gin.H{"error": "运维账号无权管理用户或平台设置"})
				c.Abort()
				return
			}
		}
		c.Next()
	}
}

// listUsersHandler GET /api/users
func listUsersHandler(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": listPublicUsers(), "total": userCount()})
}

// listRolesHandler GET /api/roles
func listRolesHandler(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"items": rolesCatalog})
}

type createUserReq struct {
	Username    string `json:"username" binding:"required"`
	Password    string `json:"password" binding:"required"`
	Role        string `json:"role" binding:"required"`
	DisplayName string `json:"displayName"`
}

// createUserHandler POST /api/users
func createUserHandler(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}
	var req createUserReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if len(req.Username) < 2 || strings.ContainsAny(req.Username, " /\\") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "用户名至少 2 个字符，且不能包含空格或斜杠"})
		return
	}
	if len(req.Password) < 8 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "密码至少 8 位"})
		return
	}
	if !validRole(req.Role) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "角色必须是 admin/operator/viewer"})
		return
	}
	hash, err := hashPassword(req.Password)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "密码加密失败"})
		return
	}
	users.mu.Lock()
	defer users.mu.Unlock()
	if _, exists := users.users[req.Username]; exists {
		c.JSON(http.StatusConflict, gin.H{"error": "用户名已存在"})
		return
	}
	now := time.Now().Format(time.RFC3339)
	if req.DisplayName == "" {
		req.DisplayName = req.Username
	}
	users.users[req.Username] = &platformUser{
		Username: req.Username, PasswordHash: hash, Role: req.Role,
		DisplayName: req.DisplayName, Enabled: true, CreatedAt: now, UpdatedAt: now,
	}
	if err := users.saveLocked(); err != nil {
		delete(users.users, req.Username)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存用户失败: " + err.Error()})
		return
	}
	recordAudit(c, "用户管理", req.Username, "创建用户，角色="+req.Role)
	c.JSON(http.StatusOK, gin.H{"message": "用户已创建", "item": publicUser{
		Username: req.Username, Role: req.Role, DisplayName: req.DisplayName,
		Enabled: true, CreatedAt: now, UpdatedAt: now,
	}})
}

type updateUserReq struct {
	Role        string `json:"role"`
	DisplayName string `json:"displayName"`
	Enabled     *bool  `json:"enabled"`
}

// updateUserHandler PUT /api/users/:username
func updateUserHandler(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}
	name := c.Param("username")
	var req updateUserReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	if req.Role != "" && !validRole(req.Role) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "角色不合法"})
		return
	}
	users.mu.Lock()
	defer users.mu.Unlock()
	u, ok := users.users[name]
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "用户不存在"})
		return
	}
	if name == "admin" && req.Role != "" && req.Role != "admin" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不能降级内置管理员账号"})
		return
	}
	if name == "admin" && req.Enabled != nil && !*req.Enabled {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不能停用内置管理员账号"})
		return
	}
	if req.Role != "" {
		u.Role = req.Role
	}
	if req.DisplayName != "" {
		u.DisplayName = req.DisplayName
	}
	if req.Enabled != nil {
		u.Enabled = *req.Enabled
	}
	u.UpdatedAt = time.Now().Format(time.RFC3339)
	if err := users.saveLocked(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存用户失败: " + err.Error()})
		return
	}
	recordAudit(c, "用户管理", name, "更新用户角色/状态")
	c.JSON(http.StatusOK, gin.H{"message": "用户已更新", "item": publicUser{
		Username: u.Username, Role: u.Role, DisplayName: u.DisplayName,
		Enabled: u.Enabled, CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt,
	}})
}

// deleteUserHandler DELETE /api/users/:username
func deleteUserHandler(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}
	name := c.Param("username")
	if name == "admin" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不能删除内置管理员账号"})
		return
	}
	users.mu.Lock()
	defer users.mu.Unlock()
	if _, ok := users.users[name]; !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "用户不存在"})
		return
	}
	delete(users.users, name)
	if err := users.saveLocked(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存用户失败: " + err.Error()})
		return
	}
	recordAudit(c, "用户管理", name, "删除用户")
	c.JSON(http.StatusOK, gin.H{"message": "用户已删除"})
}

// resetPasswordHandler POST /api/users/:username/password
func resetPasswordHandler(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}
	name := c.Param("username")
	var req struct {
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}
	// 留空时自动生成一次性口令，管理员可在页面上复制后交给用户。
	temp := false
	if req.Password == "" {
		req.Password = randomToken(6)
		temp = true
	}
	if len(req.Password) < 8 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "密码至少 8 位"})
		return
	}
	hash, err := hashPassword(req.Password)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "密码加密失败"})
		return
	}
	users.mu.Lock()
	defer users.mu.Unlock()
	u, ok := users.users[name]
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "用户不存在"})
		return
	}
	u.PasswordHash = hash
	u.UpdatedAt = time.Now().Format(time.RFC3339)
	if err := users.saveLocked(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存用户失败: " + err.Error()})
		return
	}
	recordAudit(c, "用户管理", name, "重置密码")
	resp := gin.H{"message": "密码已重置"}
	if temp {
		resp["temporaryPassword"] = req.Password
	}
	c.JSON(http.StatusOK, resp)
}
