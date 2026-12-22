package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// =============================================================================
// AIOps 代理层
//   管理平台后端代理集群内 AIOps 引擎的 API（aiops:30090），
//   前端只访问管理平台，避免跨域与暴露内部地址。
//   AIOps 引擎自身不可用时返回降级错误，不影响平台其它功能。
// =============================================================================

var aiopsURL = envOr("AIOPS_URL", "http://192.0.2.10:30090")

// aiopsAnalysis 代理 AIOps 引擎的完整分析结果
func aiopsAnalysis(c *gin.Context) {
	resp, err := monitorHTTP.Get(strings.TrimRight(aiopsURL, "/") + "/api/analysis")
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "AIOps 引擎不可用: " + err.Error()})
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("AIOps 引擎返回 HTTP %d", resp.StatusCode)})
		return
	}
	var result map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "解析 AIOps 结果失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, result)
}

// aiopsHealth 检查 AIOps 引擎健康状态（供前端显示连接状态）
func aiopsHealth(c *gin.Context) {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(strings.TrimRight(aiopsURL, "/") + "/healthz")
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"ok": false, "url": aiopsURL})
		return
	}
	defer resp.Body.Close()
	c.JSON(http.StatusOK, gin.H{"ok": resp.StatusCode == http.StatusOK, "url": aiopsURL})
}

// aiopsProxy 通用转发：把管理平台的 /api/aiops/xxx 透传到引擎的 /api/xxx
// 支持长短超时（基线/预测查询较重，放宽到 120s），POST 时透传请求体
func aiopsProxy(enginePath string, timeout time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		// 透传查询参数（如 chat 的 q、forecast 的 days）
		target := strings.TrimRight(aiopsURL, "/") + enginePath
		if c.Request.URL.RawQuery != "" {
			target += "?" + c.Request.URL.RawQuery
		}
		req, err := http.NewRequest(c.Request.Method, target, c.Request.Body)
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "构造请求失败: " + err.Error()})
			return
		}
		req.Header.Set("Content-Type", c.Request.Header.Get("Content-Type"))
		client := &http.Client{Timeout: timeout}
		resp, err := client.Do(req)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "AIOps 引擎不可用: " + err.Error()})
			return
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "读取 AIOps 响应失败: " + err.Error()})
			return
		}
		c.Data(resp.StatusCode, "application/json; charset=utf-8", data)
	}
}
