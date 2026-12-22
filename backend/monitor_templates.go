package main

// 监控模板管理：内置模板只读 + 自定义模板导入/删除 + 导入说明。
// 设计要点（对应 2026-12-01 需求）：
//  1. 自定义模板存放在内置目录的 custom/ 子目录，与内置文件物理隔离，
//     内置文件永远只读，避免误覆盖集群在用的告警规则/采集配置；
//  2. 文件名白名单校验（字母数字._-），后缀仅允许 .yaml/.yml/.json/.sh，
//     JSON 内容做真实解析校验，并识别 Grafana 面板 / Prometheus 规则两类结构；
//  3. 每次导入/删除都双写留痕：monitor-activities.jsonl + audit.jsonl；
//  4. 单文件上限 2MB——模板是文本配置，超限基本说明传错了文件。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// maxTemplateSize 单个模板文件上限（2MB）
const maxTemplateSize = 2 << 20

// allowedTplExt 允许导入的文件后缀（与模板库展示过滤口径一致）
var allowedTplExt = map[string]bool{".yaml": true, ".yml": true, ".json": true, ".sh": true}

// tplNameRe 文件名白名单：防止路径穿越与奇怪字符进服务器
var tplNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// customTplDir 自定义模板目录：内置目录下的 custom/ 子目录；
// 内置目录不存在时（本地开发环境）退到系统临时目录，保证接口可用。
func customTplDir() string {
	if p := os.Getenv("K8M_CUSTOM_TPL_DIR"); p != "" {
		return p
	}
	p := filepath.Join(nodeMonitorDir, "custom")
	if _, err := os.Stat(nodeMonitorDir); err != nil {
		return filepath.Join(os.TempDir(), "k8m-custom-templates")
	}
	return p
}

// tplSummary 是模板库列表项：在原有字段上增加 source（built-in / custom），
// 前端据此渲染"内置/自定义"标签，并只给自定义行显示删除按钮。
type tplSummary struct {
	Name    string `json:"name"`
	Desc    string `json:"desc"`
	Size    int64  `json:"size"`
	Source  string `json:"source"` // built-in / custom
	Custom  bool   `json:"custom"`
	ModTime string `json:"modTime,omitempty"`
}

// listTplDir 读取一个模板目录，返回文件摘要列表（过滤后缀、跳过子目录）。
func listTplDir(dir, source string) []tplSummary {
	items := make([]tplSummary, 0)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return items // 目录不存在返回空，不报错（custom 目录首次使用前不存在是正常的）
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if !allowedTplExt[ext] {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		desc := templateDesc[e.Name()]
		if source == "custom" {
			// 自定义模板的说明优先读同名的 .desc 旁文件（导入时写入），没有则给默认话术
			desc = readTplSideDesc(dir, e.Name())
		}
		items = append(items, tplSummary{
			Name:    e.Name(),
			Desc:    desc,
			Size:    info.Size(),
			Source:  source,
			Custom:  source == "custom",
			ModTime: info.ModTime().Format("2006-01-02 15:04"),
		})
	}
	return items
}

// readTplSideDesc 读取自定义模板的说明：存成 <文件名>.desc 纯文本，避免改动模板本身。
func readTplSideDesc(dir, name string) string {
	data, err := os.ReadFile(filepath.Join(dir, name+".desc"))
	if err != nil || len(data) == 0 {
		return "自定义导入模板（导入时可填写说明）"
	}
	return strings.TrimSpace(string(data))
}

// writeTplSideDesc 写说明旁文件，失败不影响主流程。
func writeTplSideDesc(dir, name, desc string) {
	_ = os.WriteFile(filepath.Join(dir, name+".desc"), []byte(strings.TrimSpace(desc)), 0644)
}

// monitorTemplatesImport POST /api/monitor/templates/import —— 导入自定义模板
// 请求体：{ name: 文件名, desc: 说明, content: 文件内容 }
func monitorTemplatesImport(c *gin.Context) {
	if !requireAdminOrOperator(c) {
		return
	}
	var req struct {
		Name    string `json:"name"`
		Desc    string `json:"desc"`
		Content string `json:"content"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求格式错误"})
		return
	}

	// ---- 1. 文件名校验：先拒绝原始输入里的路径分隔符与 ..（端到端测试踩过：
	// 先 Base 后校验会把 ../../etc/passwd.json 静默改名为 passwd.json 收进来），
	// 再用 Base 兜底，最后过白名单正则，杜绝路径穿越与奇怪字符进服务器 ----
	raw := strings.TrimSpace(req.Name)
	if raw != filepath.Base(raw) || strings.Contains(raw, "..") || strings.ContainsAny(raw, `/\`) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "文件名不允许包含路径分隔符或 .."})
		return
	}
	name := filepath.Base(raw)
	if !tplNameRe.MatchString(name) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "文件名只能包含字母、数字、点、下划线、连字符，且以字母或数字开头"})
		return
	}
	ext := strings.ToLower(filepath.Ext(name))
	if !allowedTplExt[ext] {
		c.JSON(http.StatusBadRequest, gin.H{"error": "仅支持 .yaml / .yml / .json / .sh 文件"})
		return
	}

	// ---- 2. 内容校验：非空、大小上限 ----
	content := req.Content
	if strings.TrimSpace(content) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "模板内容为空"})
		return
	}
	if len(content) > maxTemplateSize {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("文件超过 2MB 上限（实际 %.1fMB）", float64(len(content))/1024/1024)})
		return
	}

	// ---- 3. 类型化校验 + 结构识别，给说明自动补充关键信息 ----
	autoNote := ""
	if ext == ".json" {
		var probe map[string]interface{}
		if err := json.Unmarshal([]byte(content), &probe); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "JSON 解析失败：" + err.Error()})
			return
		}
		// Grafana 面板：顶层有 panels 数组
		if panels, ok := probe["panels"].([]interface{}); ok {
			autoNote = fmt.Sprintf("Grafana 面板（%d 个图表）", len(panels))
		} else if _, ok := probe["groups"]; ok {
			autoNote = "Prometheus 规则文件（JSON 格式）"
		} else {
			autoNote = "JSON 配置文件"
		}
	} else if ext == ".yaml" || ext == ".yml" {
		// YAML 不引第三方库做完整校验，只做常见结构提示；真正生效以 kubectl apply 为准
		switch {
		case strings.Contains(content, "kind: PrometheusRule") || strings.Contains(content, "alert:"):
			autoNote = "疑似 Prometheus 告警规则"
		case strings.Contains(content, "kind: ServiceMonitor") || strings.Contains(content, "kind: PodMonitor"):
			autoNote = "疑似采集配置（ServiceMonitor/PodMonitor）"
		case strings.Contains(content, "kind:"):
			autoNote = "K8s YAML 清单"
		default:
			autoNote = "YAML 配置文件"
		}
	} else {
		autoNote = "Shell 脚本"
	}
	builtinPath := filepath.Join(nodeMonitorDir, name)
	if _, err := os.Stat(builtinPath); err == nil {
		c.JSON(http.StatusConflict, gin.H{"error": "与内置模板重名，请换一个文件名（内置模板只读，不允许覆盖）"})
		return
	}

	dir := customTplDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "创建自定义模板目录失败: " + err.Error()})
		return
	}
	target := filepath.Join(dir, name)

	// ---- 4. 落盘：同名为覆盖更新，说明旁文件同步写 ----
	action := "导入监控模板"
	if _, err := os.Stat(target); err == nil {
		action = "覆盖更新监控模板"
	}
	if err := os.WriteFile(target, []byte(content), 0644); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "写入模板失败: " + err.Error()})
		return
	}
	desc := strings.TrimSpace(req.Desc)
	if desc == "" {
		desc = autoNote
	} else {
		desc = desc + "；识别：" + autoNote
	}
	writeTplSideDesc(dir, name, desc)

	// ---- 5. 双写留痕（audit 中间件已排除本路径，不会重复） ----
	id := fmt.Sprintf("TPL-%s", time.Now().Format("20060102-150405"))
	detail := fmt.Sprintf("%s：%s（%s，%.1fKB）；说明：%s", action, name, autoNote, float64(len(content))/1024, desc)
	actPath := recordMonitorActivity(c, action, name, detail, id)
	recordAudit(c, action, name, detail)

	c.JSON(http.StatusOK, gin.H{
		"id": id, "name": name, "desc": desc, "dir": dir,
		"activityFile": actPath, "auditFile": auditFilePath(),
		"message": "模板已导入到 " + dir + "，可在模板库查看/下载；如需生效请按导入说明执行对应 apply/导入步骤",
	})
}

// monitorTemplateDelete DELETE /api/monitor/templates/custom/:name —— 删除自定义模板
// 只允许删 custom/ 目录下的文件，内置模板物理隔离、不可能被本接口碰到。
func monitorTemplateDelete(c *gin.Context) {
	if !requireAdminOrOperator(c) {
		return
	}
	raw := c.Param("name")
	if raw != filepath.Base(raw) || strings.Contains(raw, "..") || strings.ContainsAny(raw, `/\`) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "文件名不允许包含路径分隔符或 .."})
		return
	}
	name := filepath.Base(raw)
	if !tplNameRe.MatchString(name) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "文件名不合法"})
		return
	}
	dir := customTplDir()
	target := filepath.Join(dir, name)
	if _, err := os.Stat(target); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "自定义模板不存在"})
		return
	}
	if err := os.Remove(target); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "删除失败: " + err.Error()})
		return
	}
	// 说明旁文件一并清理（不存在则忽略错误）
	_ = os.Remove(filepath.Join(dir, name+".desc"))

	id := fmt.Sprintf("TPL-%s", time.Now().Format("20060102-150405"))
	detail := fmt.Sprintf("删除自定义模板：%s（仅删除模板文件本身，不影响已在集群生效的配置）", name)
	actPath := recordMonitorActivity(c, "删除自定义模板", name, detail, id)
	recordAudit(c, "删除自定义模板", name, detail)

	c.JSON(http.StatusOK, gin.H{"id": id, "activityFile": actPath, "message": "已删除并留痕"})
}

// tplImportGuide 导入说明：与前端页面文案同源，接口里再给一份，方便脚本/文档引用。
func tplImportGuide() []gin.H {
	return []gin.H{
		{"step": 1, "title": "准备模板文件", "text": "支持 Prometheus 告警规则(.yaml)、采集配置 ServiceMonitor(.yaml)、Grafana 面板(.json)、运维脚本(.sh)，单文件不超过 2MB；JSON 会在导入时做真实解析校验。"},
		{"step": 2, "title": "在模板库上传", "text": "点击「上传模板」，选择本地文件或直接粘贴内容，填写说明后提交。文件保存到服务器 " + nodeMonitorDir + "/custom/，与内置模板隔离，同名重复上传为覆盖更新。"},
		{"step": 3, "title": "让模板生效（按类型）", "text": ""},
		{"step": 4, "title": "验证与回退", "text": "告警规则在 Prometheus UI 的 Alerts 页确认；采集目标到「采集目标」Tab 看 health=up；面板到 Grafana 打开。自定义模板可随时删除，删除只删模板文件，不影响已经 apply 进集群的配置。"},
	}
}

// tplApplyExamples 各类型模板的生效命令示例（前端导入说明里直接展示）
func tplApplyExamples() []gin.H {
	return []gin.H{
		{"type": "告警规则 YAML", "cmd": "kubectl apply -f /opt/node-monitor/custom/xxx.yaml\n# 若规则是合并进 ConfigMap 的，改完后执行：\ncurl -X POST http://10.96.0.10:9090/-/reload"},
		{"type": "Grafana 面板 JSON", "cmd": "# 方式一：Grafana 页面 Dashboards → Import 上传该 JSON\n# 方式二：参照内置 import-dashboard.sh 改文件名后执行\nbash /opt/node-monitor/import-dashboard.sh"},
		{"type": "ServiceMonitor YAML", "cmd": "kubectl apply -f /opt/node-monitor/custom/xxx.yaml\nkubectl get servicemonitor -n monitoring"},
	}
}

// monitorTemplateGuide GET /api/monitor/templates/guide —— 导入说明
func monitorTemplateGuide(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"steps":    tplImportGuide(),
		"examples": tplApplyExamples(),
		"customDir": customTplDir(),
		"maxSize":  maxTemplateSize,
		"allowedExt": []string{".yaml", ".yml", ".json", ".sh"},
	})
}

// ensureSortTpl 列表统一按「自定义在前、同名按文件名」排序，前端不再重复排。
func ensureSortTpl(items []tplSummary) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Custom != items[j].Custom {
			return items[i].Custom // 自定义排前面，刚传的就在最上面
		}
		return items[i].Name < items[j].Name
	})
}
