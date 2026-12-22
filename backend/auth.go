package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"
)

var jwtSecret = []byte(os.Getenv("JWT_SECRET"))
var adminUser string
var adminPass string

// randomHex 生成 n 字节安全随机数的十六进制字符串，用于缺省凭据，避免仓库中硬编码口令。
func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func init() {
	if len(jwtSecret) == 0 {
		s, err := randomHex(32)
		if err != nil {
			panic("无法生成随机 JWT 密钥，请显式设置 JWT_SECRET: " + err.Error())
		}
		jwtSecret = []byte(s)
		log.Println("[auth] 未设置 JWT_SECRET，已生成随机临时密钥；重启后旧令牌失效，生产环境请显式配置")
	}
	adminUser = os.Getenv("ADMIN_USER")
	if adminUser == "" {
		adminUser = "admin"
	}
	adminPass = os.Getenv("ADMIN_PASSWORD")
	if adminPass == "" {
		s, err := randomHex(12)
		if err != nil {
			panic("无法生成初始管理员密码，请显式设置 ADMIN_PASSWORD: " + err.Error())
		}
		adminPass = s
		log.Printf("[auth] 未设置 ADMIN_PASSWORD，已为初始管理员 %s 生成随机密码：%s（仅输出到本次启动日志，请妥善保存；生产环境请显式配置）", adminUser, adminPass)
	}
}

type loginReq struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

// Login 登录，返回带角色信息的 JWT。
// 用户来源：优先 users.json 中的平台用户（bcrypt 哈希），保证多用户/角色可用。
func Login(c *gin.Context) {
	var req loginReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误"})
		return
	}

	users.mu.RLock()
	u, ok := users.users[req.Username]
	users.mu.RUnlock()
	if !ok || !u.Enabled || !checkPassword(u.PasswordHash, req.Password) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "用户名或密码错误"})
		return
	}
	signed, err := issueToken(u)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "生成令牌失败"})
		return
	}
	recordAudit(c, "登录", req.Username, "登录成功，角色="+u.Role)
	c.JSON(http.StatusOK, gin.H{
		"token": signed, "username": u.Username, "role": u.Role,
		"displayName": u.DisplayName, "expiresIn": 8 * 3600,
	})
}

// parseToken 解析并校验 JWT，返回用户名（兼容 WebSocket 等只用用户名的调用方）
func parseToken(tokenStr string) (string, error) {
	id, err := parseIdentity(tokenStr)
	if err != nil {
		return "", err
	}
	return id.Username, nil
}

// authFromRequest 从请求中提取并校验令牌。
// 浏览器 WebSocket 无法自定义请求头，因此额外支持 ?token= 传参。
func authFromRequest(c *gin.Context) (string, error) {
	tokenStr := c.Query("token")
	if tokenStr == "" {
		auth := c.GetHeader("Authorization")
		if len(auth) > 7 && auth[:7] == "Bearer " {
			tokenStr = auth[7:]
		}
	}
	if tokenStr == "" {
		return "", fmt.Errorf("未提供认证令牌")
	}
	return parseToken(tokenStr)
}

// AuthMiddleware JWT 鉴权中间件
func AuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		auth := c.GetHeader("Authorization")
		if len(auth) < 8 || auth[:7] != "Bearer " {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "未提供认证令牌"})
			c.Abort()
			return
		}
		id, err := parseIdentity(auth[7:])
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
			c.Abort()
			return
		}
		// 新令牌做实时用户校验：删除/停用后立即失效。
		// 旧令牌（没有 role 字段）保持升级前行为，直到自然过期。
		if !id.Legacy {
			users.mu.RLock()
			u, exists := users.users[id.Username]
			active := exists && u.Enabled
			users.mu.RUnlock()
			if !active {
				c.JSON(http.StatusUnauthorized, gin.H{"error": "用户已不存在或被停用"})
				c.Abort()
				return
			}
		}
		c.Set("username", id.Username)
		c.Set("role", id.Role)
		c.Set("displayName", id.DisplayName)
		c.Next()
	}
}
