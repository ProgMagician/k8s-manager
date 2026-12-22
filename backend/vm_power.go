package main

// ============================================================
// vm_power.go —— 虚拟机电源管理（开机 / 关机 / 重启）
// ============================================================
// 背景：集群节点是 VMware Workstation 虚拟机。
//   - 关机/重启：可以 SSH 进 guest 执行（见 node_ops.go 的 nodePower）；
//   - 开机：guest 已断电，SSH 不可用，Wake-on-LAN 对虚拟网卡无效，
//     只能由宿主机上的 vmrun 命令执行。
// 因此这里把"开机"请求转发给运行在宿主机（Windows）上的轻量代理
// （vm-power-agent/power_agent.py），由它调用 vmrun。
//
// 链路：前端 → 本后端 /api/vm/* → 宿主机代理 192.0.2.1:18081 → vmrun
//
// 配置项（环境变量，均可选）：
//   VM_AGENT_URL   宿主机代理地址，默认 http://192.0.2.1:18081
//   VM_AGENT_TOKEN 代理鉴权 token，必须与宿主机 config.json 一致
// ============================================================

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
)

// vmAgentBase 宿主机代理地址
func vmAgentBase() string {
	if v := os.Getenv("VM_AGENT_URL"); v != "" {
		return v
	}
	return "http://192.0.2.1:18081"
}

// vmAgentToken 代理鉴权 token（必须运行时通过 VM_AGENT_TOKEN 注入，不内置默认值）
func vmAgentToken() string {
	return os.Getenv("VM_AGENT_TOKEN")
}

// vmAgentRequest 向宿主机代理发请求，统一带 token，超时 30s（vmrun 开机可能较慢）
func vmAgentRequest(method, path string, body interface{}) ([]byte, int, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, vmAgentBase()+path, reader)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("X-Agent-Token", vmAgentToken())
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 40 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("无法连接宿主机代理(%s)：%v", vmAgentBase(), err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	return data, resp.StatusCode, err
}

// vmAgentHealth GET /api/vm/health —— 宿主机代理是否在线
func vmAgentHealth(c *gin.Context) {
	data, code, err := vmAgentRequest(http.MethodGet, "/health", nil)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"ok": false, "error": err.Error(),
			"hint": "请确认宿主机已运行 vm-power-agent（启动文件夹自启），且 VM_AGENT_URL 指向正确的宿主机 IP",
		})
		return
	}
	// 透传代理 JSON
	c.Data(code, "application/json; charset=utf-8", data)
}

// vmList GET /api/vm/list —— 列出所有受管虚拟机及电源状态
func vmList(c *gin.Context) {
	data, code, err := vmAgentRequest(http.MethodGet, "/vms", nil)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	c.Data(code, "application/json; charset=utf-8", data)
}

// vmPower POST /api/vm/power —— 执行电源操作
// body: {"vm":"k8s-master01","action":"on|off|reset"}
// 说明：关机/重启也可以用这个接口（走宿主机 vmrun），比 SSH 更可靠——
//       因为 SSH 关机时连接会断开，而宿主机 vmrun 不受影响。
func vmPower(c *gin.Context) {
	var req struct {
		VM     string `json:"vm" binding:"required"`
		Action string `json:"action" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误：需要 vm 和 action"})
		return
	}
	if req.Action != "on" && req.Action != "off" && req.Action != "reset" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "action 只能是 on/off/reset"})
		return
	}
	data, code, err := vmAgentRequest(http.MethodPost, "/power", map[string]string{
		"vm": req.VM, "action": req.Action,
	})
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	actionCN := map[string]string{"on": "开机", "off": "关机", "reset": "重启"}[req.Action]
	_ = actionCN
	c.Data(code, "application/json; charset=utf-8", data)
}
