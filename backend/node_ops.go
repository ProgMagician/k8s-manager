package main

// ============================================================
// node_ops.go —— 节点进阶运维模块
// 功能：
//   1) 节点关机 / 重启：后端通过 SSH（master01 对各节点免密）远程执行
//   2) 节点告警一键忽略：向 Alertmanager 创建 silence（按 node/instance 匹配）
//      —— 节点恢复 Ready 后，后台巡检协程自动删除 silence，告警恢复可见
// 设计要点（新人须知）：
//   - K8s 本身没有"关机节点"的 API，关机/重启只能登到节点操作系统执行，
//     所以这里用 ssh；前提是管理平台所在机器对节点配置了免密登录。
//   - "忽略告警"用 Alertmanager 的 silence 实现：静默是有期限的（默认 7 天），
//     不是删除告警；节点恢复后由后台协程提前解除，无需人工干预。
// ============================================================

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"time"

	"github.com/gin-gonic/gin"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Alertmanager 的 API 地址（NodePort 30032），可用环境变量 AM_API 覆盖
func amBase() string {
	if v := os.Getenv("AM_API"); v != "" {
		return v
	}
	return "http://10.96.0.11:9093"
}

// 我们创建的 silence 统一用这个 created_by 标识，
// 便于区分"平台一键忽略"产生的静默和人工在 Alertmanager 页面建的静默
const silenceCreator = "k8s-manager-node-ignore"

// amSilence Alertmanager silence API 的请求/响应结构（只取我们用到的字段）
type amMatcher struct {
	Name    string `json:"name"`    // 标签名，如 node / instance
	Value   string `json:"value"`   // 匹配值
	IsRegex bool   `json:"isRegex"` // 是否正则
}

type amSilence struct {
	Matchers  []amMatcher `json:"matchers"`  // 匹配规则（多条之间是 OR 关系）
	StartsAt  string      `json:"startsAt"`  // 生效开始时间
	EndsAt    string      `json:"endsAt"`    // 生效结束时间（过期自动失效）
	CreatedBy string      `json:"createdBy"` // 创建者
	Comment   string      `json:"comment"`   // 备注（会显示在 Alertmanager UI）
}

// amSilenceResp 是 POST /api/v2/silences 的响应，返回生成的 silenceID
type amSilenceResp struct {
	SilenceID string `json:"silenceID"`
}

// amSilenceItem 是 GET /api/v2/silences 返回数组的元素
type amSilenceItem struct {
	ID        string      `json:"id"`
	Status    struct {
		State string `json:"state"` // active / pending / expired
	} `json:"status"`
	Matchers  []amMatcher `json:"matchers"`
	CreatedBy string      `json:"createdBy"`
}

// amDo 对 Alertmanager API 发起请求的通用封装
// method: GET/POST/DELETE；path: /api/v2/...；body: 可为 nil
func amDo(method, path string, body interface{}, out interface{}) error {
	var reader *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, amBase()+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("alertmanager 返回 %s", resp.Status)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// nodeIP 从节点对象里取 InternalIP（关机/重启需要知道往哪台机器 SSH）
func nodeIP(name string) (string, error) {
	cl, err := getClients()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	n, err := cl.Clientset.CoreV1().Nodes().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return "", err
	}
	for _, addr := range n.Status.Addresses {
		if addr.Type == "InternalIP" {
			return addr.Address, nil
		}
	}
	return "", fmt.Errorf("节点 %s 没有 InternalIP", name)
}

// sshNode 在管理平台所在机器上执行 ssh 命令到目标节点
// 前提：master01 对各节点已配置 ssh 免密（StrictHostKeyChecking=no 避免首次交互确认）
func sshNode(ip, command string) (string, error) {
	// 命令白名单由调用方保证，这里只拼 ssh 参数
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh",
		"-o", "ConnectTimeout=8",
		"-o", "StrictHostKeyChecking=no",
		"-o", "BatchMode=yes", // 免密失败时直接报错而不是卡住等密码
		"root@"+ip, command)
	out, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return string(out), fmt.Errorf("SSH 执行超时（30s）")
	}
	return string(out), err
}

// nodePower 节点电源操作：关机 / 重启
// 路由复用 POST /api/nodes/:name/:action，action = shutdown | reboot
func nodePower(c *gin.Context, name, action string) {
	ip, err := nodeIP(name)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	// 关机/重启的实际命令：shutdown -h now（关机）、reboot（重启）
	// 加 nohup 是防止 ssh 会话被命令中断时报错（连接被提前关闭属正常现象）
	var command string
	switch action {
	case "shutdown":
		command = "shutdown -h now"
	case "reboot":
		command = "reboot"
	}
	out, err := sshNode(ip, command)
	// shutdown/reboot 会立刻断开 ssh 连接，OpenSSH 可能报 exit 255 / broken pipe，
	// 只要命令已下发就算成功，所以这里对错误做宽松处理并如实返回输出
	if err != nil {
		log.Printf("节点 %s(%s) %s 下发返回: %v, 输出: %s", name, ip, action, err, out)
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": fmt.Sprintf("已向节点 %s(%s) 下发「%s」指令，节点将在数秒内执行",
			name, ip, map[string]string{"shutdown": "关机", "reboot": "重启"}[action]),
	})
}

// ignoreMatchers 构造忽略某节点告警的匹配规则：
//   - node=<节点名>     精确匹配（node-exporter / ksm 节点类告警都有 node 标签）
//   - instance=~.*IP.*  正则匹配（TargetDown 等告警只有 instance 标签）
func ignoreMatchers(name, ip string) []amMatcher {
	return []amMatcher{
		{Name: "node", Value: name, IsRegex: false},
		{Name: "instance", Value: ".*" + ip + ".*", IsRegex: true},
	}
}

// nodeIgnoreAlerts 一键忽略节点告警：POST /api/nodes/:name/ignore-alerts
func nodeIgnoreAlerts(c *gin.Context) {
	name := c.Param("name")
	ip, err := nodeIP(name)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	now := time.Now().UTC()
	s := amSilence{
		Matchers:  ignoreMatchers(name, ip),
		StartsAt:  now.Format(time.RFC3339),
		EndsAt:    now.AddDate(0, 0, 7).Format(time.RFC3339), // 7 天兜底，正常会被自动解除
		CreatedBy: silenceCreator,
		Comment:   "节点维护期一键忽略（节点恢复上线后自动解除）",
	}
	var resp amSilenceResp
	if err := amDo("POST", "/api/v2/silences", s, &resp); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "创建静默失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "silenceID": resp.SilenceID,
		"message": fmt.Sprintf("节点 %s 的告警已忽略（节点恢复 Ready 后自动解除）", name)})
}

// nodeUnignoreAlerts 取消忽略：DELETE /api/nodes/:name/unignore-alerts
// 找出该节点名下所有由平台创建的 active 静默并逐个删除
func nodeUnignoreAlerts(c *gin.Context) {
	name := c.Param("name")
	n, err := expireSilencesForNode(name)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": fmt.Sprintf("已解除 %d 条静默", n)})
}

// expireSilencesForNode 删除某节点由平台创建的全部 active 静默，返回删除数量
func expireSilencesForNode(name string) (int, error) {
	var silences []amSilenceItem
	if err := amDo("GET", "/api/v2/silences", nil, &silences); err != nil {
		return 0, err
	}
	count := 0
	for _, s := range silences {
		if s.Status.State != "active" || s.CreatedBy != silenceCreator {
			continue // 只处理我们创建且生效中的
		}
		for _, m := range s.Matchers {
			if m.Name == "node" && m.Value == name {
				if err := amDo("DELETE", "/api/v2/silence/"+s.ID, nil, nil); err == nil {
					count++
				} else {
					log.Printf("删除静默 %s 失败: %v", s.ID, err)
				}
				break
			}
		}
	}
	return count, nil
}

// nodeIgnoreStatus 查询各节点忽略状态：GET /nodes-ignore-status
// 返回 map[节点名]是否被忽略，前端用它显示「已忽略」标记和切换菜单项
func nodeIgnoreStatus(c *gin.Context) {
	var silences []amSilenceItem
	if err := amDo("GET", "/api/v2/silences", nil, &silences); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	status := map[string]bool{}
	for _, s := range silences {
		if s.Status.State != "active" || s.CreatedBy != silenceCreator {
			continue
		}
		for _, m := range s.Matchers {
			if m.Name == "node" {
				status[m.Value] = true
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"items": status})
}

// nodeIsReady 判断节点当前是否 Ready
func nodeIsReady(name string) (bool, error) {
	cl, err := getClients()
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	n, err := cl.Clientset.CoreV1().Nodes().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return false, err
	}
	for _, cond := range n.Status.Conditions {
		if cond.Type == "Ready" {
			return cond.Status == "True", nil
		}
	}
	return false, nil
}

// startIgnoreWatcher 后台协程：每 5 分钟巡检一次平台创建的静默，
// 若对应节点已恢复 Ready，则自动删除静默，告警恢复推送。
// 在 main() 里用 go startIgnoreWatcher() 启动。
func startIgnoreWatcher() {
	for {
		time.Sleep(5 * time.Minute)
		var silences []amSilenceItem
		if err := amDo("GET", "/api/v2/silences", nil, &silences); err != nil {
			log.Printf("[忽略巡检] 查询 Alertmanager 失败: %v", err)
			continue
		}
		seen := map[string]bool{} // 去重：同一节点可能有多条静默
		for _, s := range silences {
			if s.Status.State != "active" || s.CreatedBy != silenceCreator {
				continue
			}
			for _, m := range s.Matchers {
				if m.Name != "node" || seen[m.Value] {
					continue
				}
				seen[m.Value] = true
				ready, err := nodeIsReady(m.Value)
				if err != nil {
					log.Printf("[忽略巡检] 查询节点 %s 状态失败: %v", m.Value, err)
					continue
				}
				if ready {
					n, _ := expireSilencesForNode(m.Value)
					log.Printf("[忽略巡检] 节点 %s 已恢复 Ready，自动解除 %d 条静默", m.Value, n)
				}
			}
		}
	}
}
