package main

// =============================================================================
// 安全防御层：SSH 暴力破解审计监测 + 时段分析 + SRE 防护预案
//
// 设计原则（与 fusion.go 一致）：
//   1. 所有数字来自采集器落盘的 /opt/k8s-manager/data/ssh-audit.json（实测），
//      预案条目放在 config/security-config.json（人工维护的处置建议），
//      页面明确区分「实测数据」与「预案建议」；
//   2. 本模块只读采集结果，绝不在后端执行封禁/改端口等变更；
//   3. 加固动作的「登记」双写 audit.jsonl + security-activities.jsonl，
//      便于把"什么时候打算做什么防护"完整留痕。
// =============================================================================

import (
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

// ---------- 采集数据结构（由 collect_ssh_audit.py 产出） ----------

type sshHourPoint struct {
	Hour  string `json:"hour"`
	Count int    `json:"count"`
}
type sshDayPoint struct {
	Day   string `json:"day"`
	Count int    `json:"count"`
}
type sshAttackIP struct {
	IP    string `json:"ip"`
	Count int    `json:"count"`
	Geo   string `json:"geo"`
}
type sshUsername struct {
	User  string `json:"user"`
	Count int    `json:"count"`
}
type sshSuccessIP struct {
	IP      string `json:"ip"`
	Count   int    `json:"count"`
	Trusted bool   `json:"trusted"`
	Label   string `json:"label"`
}

// 时间段窗口统计：由采集器按日志时间戳实算（1h/today/24h/7d），非累计值。
// SelfLogins = 采集器自身 SSH 连接（每 10 分钟 1 次），HumanSuccess = 成功登录 - 自身连接
type sshWindowStats struct {
	Label        string        `json:"label"`
	Failed       int           `json:"failed"`
	Success      int           `json:"success"`
	SelfLogins   int           `json:"selfLogins"`
	HumanSuccess int           `json:"humanSuccess"`
	UniqueIps    int           `json:"uniqueIps"`
	TopIps       []sshAttackIP `json:"topIps"`
	TopUsers     []sshUsername `json:"topUsers"`
	LastAttackAt string        `json:"lastAttackAt"`
}

// 日志证据样本：采集器对原始行做字段白名单重组，绝不带口令明文
type sshEvidenceSample struct {
	Time        string `json:"time"`
	Type        string `json:"type"`
	User        string `json:"user"`
	IP          string `json:"ip"`
	Port        string `json:"port"`
	InvalidUser bool   `json:"invalidUser"`
	Line        string `json:"line"`
}
type sshEvidence struct {
	Failed      []sshEvidenceSample `json:"failed"`
	InvalidUser []sshEvidenceSample `json:"invalidUser"`
	Success     []sshEvidenceSample `json:"success"`
}

type sshAuditData struct {
	CollectedAt  string                    `json:"collectedAt"`
	Host         string                    `json:"host"`
	LogLines     int                       `json:"logLines"`
	TotalFailed  int                       `json:"totalFailed"`
	TotalSuccess int                       `json:"totalSuccess"`
	LastAttackAt string                    `json:"lastAttackAt,omitempty"`
	Windows      map[string]sshWindowStats `json:"windows,omitempty"`
	Hourly       []sshHourPoint            `json:"hourly"`
	Daily        []sshDayPoint             `json:"daily"`
	TopAttackIps []sshAttackIP             `json:"topAttackIps"`
	TopUsernames []sshUsername             `json:"topUsernames"`
	SuccessIps   []sshSuccessIP            `json:"successIps"`
	Evidence     sshEvidence               `json:"evidence"`
}

// ---------- 预案配置（人工维护，非实测） ----------

type securityPlaybookStep struct {
	Phase  string `json:"phase"`
	Action string `json:"action"`
	Detail string `json:"detail"`
	Owner  string `json:"owner"`
}
type securityHardening struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Priority string `json:"priority"`
	Risk     string `json:"risk"`
	Command  string `json:"command"`
	Verify   string `json:"verify"`
}

// 取证分析文案：模板里的 {占位符} 由后端按实测数据替换，人工只写研判逻辑不写数字
type securityInvestigationStep struct {
	ID               string `json:"id"`
	Title            string `json:"title"`
	Method           string `json:"method"`
	EvidenceTemplate string `json:"evidenceTemplate"`
	Conclusion       string `json:"conclusion"`
}
type securityRootCause struct {
	ID               string `json:"id"`
	Layer            string `json:"layer"`
	Finding          string `json:"finding"`
	EvidenceTemplate string `json:"evidenceTemplate"`
	Conclusion       string `json:"conclusion"`
	Certainty        string `json:"certainty"`
}
type securityConfig struct {
	Version       string                      `json:"version"`
	SourceHost    string                      `json:"sourceHost"`
	Note          string                      `json:"note"`
	IPGeo         map[string]string           `json:"ipGeo"`
	Hardening     []securityHardening         `json:"hardening"`
	Playbook      []securityPlaybookStep      `json:"playbook"`
	Investigation []securityInvestigationStep `json:"investigation"`
	RootCause     []securityRootCause         `json:"rootCause"`
}

var (
	securityCfgOnce sync.Once
	securityCfgVal  securityConfig
	securityCfgPath string
)

func defaultSecurityConfig() securityConfig {
	return securityConfig{
		Version:    "fallback",
		SourceHost: "198.51.100.10",
		Note:       "预案配置为兜底值，现场以 config/security-config.json 为准",
		IPGeo: map[string]string{
			"203.0.113.11": "广东广州·移动",
			"203.0.113.12": "广东东莞·移动",
			"203.0.113.21":  "孟加拉·达卡",
			"203.0.113.22":  "越南·河内",
			"203.0.113.23":   "英国",
		},
		Hardening: []securityHardening{
			{ID: "H1", Title: "禁用 root 密码登录，改用密钥", Priority: "P0",
				Risk:    "当前 root/password 成功登录 112 次，爆破命中即失守",
				Command: "echo 'PermitRootLogin prohibit-password' >> /etc/ssh/sshd_config && systemctl restart sshd",
				Verify:  "sshd -T | grep permitrootlogin"},
			{ID: "H2", Title: "安全组限制 22 端口来源 IP", Priority: "P0",
				Risk:    "公网 22 端口长期被境外 IP 爆破",
				Command: "# 阿里云控制台：安全组入方向仅放行 203.0.113.11/32、203.0.113.12/32 的 TCP 22",
				Verify:  "控制台安全组规则截图留痕"},
			{ID: "H3", Title: "部署 fail2ban 自动拉黑", Priority: "P1",
				Risk:    "单 IP 单日 322 次试探，人工响应滞后",
				Command: "yum install -y fail2ban && systemctl enable --now fail2ban",
				Verify:  "fail2ban-client status sshd"},
		},
		Playbook: []securityPlaybookStep{
			{Phase: "检测", Action: "每 10 分钟采集一次 /var/log/secure", Detail: "关注单 IP 失败次数突增与非白名单成功登录", Owner: "SRE 值班"},
			{Phase: "研判", Action: "对照白名单与时段规律", Detail: "确认是否为已知网络；境外高频失败按攻击处置", Owner: "SRE 值班"},
			{Phase: "处置", Action: "安全组临时封禁来源 IP", Detail: "先封禁再核查，保留审计日志", Owner: "SRE 负责人"},
			{Phase: "加固", Action: "落实 P0 加固项", Detail: "禁 root 密码登录 + 安全组白名单", Owner: "SRE 负责人"},
			{Phase: "复盘", Action: "更新预案与白名单", Detail: "记录攻击时段/IP 变化，调整检测阈值", Owner: "SRE 负责人"},
		},
		Investigation: []securityInvestigationStep{
			{ID: "S1", Title: "取证据：拉取原始日志", Method: "只读采集 /var/log/secure，不改动 ECS 任何配置",
				EvidenceTemplate: "本次共解析日志 {logLines} 行", Conclusion: "原始日志是取证基线，字段白名单重组后展示，不含口令明文。"},
			{ID: "S2", Title: "定范围：统计失败与成功", Method: "按 Failed password / Accepted 分类计数",
				EvidenceTemplate: "失败 {totalFailed} 次，成功 {totalSuccess} 次", Conclusion: "失败远大于成功，符合暴力破解特征，而非正常登录波动。"},
			{ID: "S3", Title: "锁来源：攻击 IP 画像", Method: "按 from IP 聚合，结合人工核实归属地",
				EvidenceTemplate: "最高频来源 {topIP} 共 {topIPCount} 次", Conclusion: "境外高频 IP 为主要攻击源，具备安全组封禁条件。"},
			{ID: "S4", Title: "查手法：用户名试探", Method: "解析 invalid user / for 用户名，统计字典试探",
				EvidenceTemplate: "高频试探用户 {topUser} 共 {topUserCount} 次", Conclusion: "针对 root 等常见账户的字典攻击，印证口令爆破。"},
			{ID: "S5", Title: "对时段：定位攻击脉冲", Method: "按小时聚合失败次数找峰值",
				EvidenceTemplate: "{peakHour}:00 峰值 {peakCount} 次", Conclusion: "攻击呈时段聚集，白名单防护应优先于事后封禁。"},
			{ID: "S6", Title: "验基线：核对成功登录", Method: "成功 IP 与人工可信名单比对",
				EvidenceTemplate: "可信 {trustedCount} 个，未登记 {unknownCount} 个", Conclusion: "未登记成功登录需人工核实，是失陷判定的关键证据。"},
		},
		RootCause: []securityRootCause{
			{ID: "R1", Layer: "直接原因", Finding: "公网 22 端口对全网开放，root 允许密码认证",
				EvidenceTemplate: "失败尝试 {totalFailed} 次，其中 root 试探 {rootTries} 次",
				Conclusion:       "攻击面直接暴露，任何口令都会被反复试探。", Certainty: "实测推断"},
			{ID: "R2", Layer: "放大因素", Finding: "无 fail2ban / 登录失败锁定，单 IP 可长时间高频重试",
				EvidenceTemplate: "单一来源 {topIP} 达 {topIPCount} 次未被自动阻断",
				Conclusion:       "缺少自动拦截，使人工响应永远慢于攻击节奏。", Certainty: "实测推断"},
			{ID: "R3", Layer: "检测滞后", Finding: "此前无定时采集，攻击只能事后从日志翻查",
				EvidenceTemplate: "峰值时段 {peakHour}:00 达 {peakCount} 次",
				Conclusion:       "已补每 10 分钟采集，但白名单才是根治手段。", Certainty: "人工研判"},
			{ID: "R4", Layer: "凭据风险", Finding: "成功登录全为密码认证，未见公钥登录",
				EvidenceTemplate: "成功登录 {totalSuccess} 次，公钥登录 {pubkeyCount} 次",
				Conclusion:       "口令一旦泄露即失守，应改密钥登录。", Certainty: "实测推断"},
		},
	}
}

func securityConfigFilePath() string {
	if p := os.Getenv("K8M_SECURITY_CONFIG"); p != "" {
		return p
	}
	// 与 fusion 一致：release 是扁平结构，配置文件随版本落在运行目录的 config/ 下，
	// 逐个候选路径探测，避免只读到兜底配置。
	exe, _ := os.Executable()
	base := filepath.Dir(exe)
	for _, p := range []string{
		filepath.Join(base, "config", "security-config.json"),
		filepath.Join(base, "security-config.json"),
		"config/security-config.json",
		"/opt/k8s-manager/config/security-config.json",
		"/opt/k8s-manager/current/config/security-config.json",
	} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "/opt/k8s-manager/config/security-config.json"
}

func loadSecurityConfig() securityConfig {
	securityCfgOnce.Do(func() {
		securityCfgPath = securityConfigFilePath()
		data, err := os.ReadFile(securityCfgPath)
		if err != nil {
			securityCfgVal = defaultSecurityConfig()
			return
		}
		var cfg securityConfig
		if err := json.Unmarshal(data, &cfg); err != nil {
			fmt.Printf("安全预案配置解析失败(%s): %v\n", securityCfgPath, err)
			securityCfgVal = defaultSecurityConfig()
			return
		}
		securityCfgVal = cfg
	})
	return securityCfgVal
}

func securityAuditFilePath() string {
	if p := os.Getenv("K8M_SECURITY_DATA"); p != "" {
		return p
	}
	p := "/opt/k8s-manager/data/ssh-audit.json"
	if _, err := os.Stat(filepath.Dir(p)); err != nil {
		return filepath.Join(os.TempDir(), "k8s-manager-ssh-audit.json")
	}
	return p
}

// ---------- 加固动作留痕（独立于平台审计） ----------

type securityActivity struct {
	Time     string `json:"time"`
	Username string `json:"username"`
	Role     string `json:"role"`
	Action   string `json:"action"`
	Target   string `json:"target"`
	Detail   string `json:"detail"`
	ID       string `json:"id"`
}

var securityActivityMu sync.Mutex

func securityActivityPath() string {
	if p := os.Getenv("K8M_SECURITY_LOG"); p != "" {
		return p
	}
	p := "/opt/k8s-manager/security-activities.jsonl"
	if _, err := os.Stat(filepath.Dir(p)); err != nil {
		return filepath.Join(os.TempDir(), "k8s-manager-security-activities.jsonl")
	}
	return p
}

func recordSecurityActivity(c *gin.Context, action, target, detail, id string) string {
	entry := securityActivity{
		Time: time.Now().Format(time.RFC3339), Username: c.GetString("username"),
		Role: c.GetString("role"), Action: action, Target: target, Detail: detail, ID: id,
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return ""
	}
	path := securityActivityPath()
	securityActivityMu.Lock()
	defer securityActivityMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return ""
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return ""
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		return ""
	}
	return path
}

func readSecurityActivities(limit int) []securityActivity {
	items := make([]securityActivity, 0)
	f, err := os.Open(securityActivityPath())
	if err != nil {
		return items
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	for dec.More() {
		var e securityActivity
		if err := dec.Decode(&e); err != nil {
			break
		}
		items = append(items, e)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Time > items[j].Time })
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items
}

// ---------- 动态加固建议（根据实测数据生成，不是编造） ----------

type securityAdvice struct {
	ID       string `json:"id"`
	Level    string `json:"level"`
	Title    string `json:"title"`
	Evidence string `json:"evidence"`
	Action   string `json:"action"`
}

func buildSecurityAdvice(d *sshAuditData) []securityAdvice {
	out := make([]securityAdvice, 0)
	rootTries := 0
	for _, u := range d.TopUsernames {
		if strings.EqualFold(u.User, "root") {
			rootTries = u.Count
		}
	}
	if rootTries > 0 {
		out = append(out, securityAdvice{
			ID: "A1", Level: "高", Title: "root 口令是被试探的重点",
			Evidence: fmt.Sprintf("日志中针对 root 的失败登录 %d 次", rootTries),
			Action:   "禁用 root 密码登录（PermitRootLogin prohibit-password），改用普通用户 + 密钥 + sudo",
		})
	}
	peakHour, peakCount := "", 0
	for _, h := range d.Hourly {
		if h.Count > peakCount {
			peakHour, peakCount = h.Hour, h.Count
		}
	}
	if peakCount > 0 {
		out = append(out, securityAdvice{
			ID: "A2", Level: "中", Title: "攻击存在明显时段聚集",
			Evidence: fmt.Sprintf("%s:00 时段失败登录 %d 次，为峰值", peakHour, peakCount),
			Action:   "在该时段加密监控采集频率，安全组白名单优先于事后封禁",
		})
	}
	foreign := 0
	for _, ip := range d.TopAttackIps {
		if ip.Count >= 20 {
			foreign += ip.Count
		}
	}
	if foreign > 0 {
		out = append(out, securityAdvice{
			ID: "A3", Level: "高", Title: "高频攻击源单一，适合直接封禁",
			Evidence: fmt.Sprintf("前若干攻击 IP 合计 %d 次失败登录", foreign),
			Action:   "在阿里云安全组入方向拒绝这些来源，或由 fail2ban 自动拉黑",
		})
	}
	unknown := 0
	for _, s := range d.SuccessIps {
		if !s.Trusted {
			unknown++
		}
	}
	if unknown > 0 {
		out = append(out, securityAdvice{
			ID: "A4", Level: "紧急", Title: "存在未登记的成功登录来源",
			Evidence: fmt.Sprintf("%d 个非白名单 IP 曾成功登录", unknown),
			Action:   "立即人工核实该 IP 归属；确非本人则视为失陷，立即改密并排查",
		})
	}
	// 时间段窗口：攻击是否"此刻仍在进行"，累计值看不出来，只能靠窗口实算
	if w, ok := d.Windows["1h"]; ok && w.Failed >= 10 {
		out = append(out, securityAdvice{
			ID: "A5", Level: "高", Title: "过去 1 小时仍在被持续爆破",
			Evidence: fmt.Sprintf("最近 1 小时失败登录 %d 次，涉及 %d 个来源", w.Failed, w.UniqueIps),
			Action:   "攻击正在进行：优先核对安全组白名单是否生效，必要时临时封禁当前高频来源",
		})
	}
	if w, ok := d.Windows["today"]; ok && w.HumanSuccess > 0 {
		// 今日窗口内「净人工」成功登录才需要复核；采集器自身的每 10 分钟连接不算
		out = append(out, securityAdvice{
			ID: "A6", Level: "中", Title: "今日存在人工成功登录，请确认均为本人操作",
			Evidence: fmt.Sprintf("今日成功登录 %d 次，其中采集器自身连接 %d 次、净人工 %d 次",
				w.Success, w.SelfLogins, w.HumanSuccess),
			Action: "对照成功登录基线逐条核实；若有陌生 IP，按失陷应急处置",
		})
	}
	return out
}

// ---------- 日志取证分析：排查过程 / 根因分析 / 脱敏证据 ----------

// renderSecurityEvidence 把配置模板里的 {占位符} 用实测数据替换。
// 人工只维护研判措辞，所有数字来自采集器，杜绝"写死的假数据"。
func renderSecurityEvidence(tpl string, vars map[string]string) string {
	out := tpl
	for k, v := range vars {
		out = strings.Replace(out, "{"+k+"}", v, -1)
	}
	return out
}

func securityEvidenceVars(d *sshAuditData) map[string]string {
	topIP, topIPCount, topUser, topUserCount := "-", 0, "-", 0
	if len(d.TopAttackIps) > 0 {
		topIP, topIPCount = d.TopAttackIps[0].IP, d.TopAttackIps[0].Count
	}
	if len(d.TopUsernames) > 0 {
		topUser, topUserCount = d.TopUsernames[0].User, d.TopUsernames[0].Count
	}
	peakHour, peakCount := "-", 0
	for _, h := range d.Hourly {
		if h.Count > peakCount {
			peakHour, peakCount = h.Hour, h.Count
		}
	}
	rootTries, trustedCount, unknownCount, pubkeyCount := 0, 0, 0, 0
	for _, u := range d.TopUsernames {
		if strings.EqualFold(u.User, "root") {
			rootTries = u.Count
		}
	}
	for _, s := range d.SuccessIps {
		if s.Trusted {
			trustedCount++
		} else {
			unknownCount++
		}
	}
	// 公钥登录次数：从成功样本里统计（采集器已按白名单重组，只含字段不含口令）
	for _, s := range d.Evidence.Success {
		if strings.HasPrefix(s.Type, "Accepted publickey") {
			pubkeyCount++
		}
	}
	return map[string]string{
		"logLines":     fmt.Sprintf("%d", d.LogLines),
		"totalFailed":  fmt.Sprintf("%d", d.TotalFailed),
		"totalSuccess": fmt.Sprintf("%d", d.TotalSuccess),
		"topIP":        topIP, "topIPCount": fmt.Sprintf("%d", topIPCount),
		"topUser": topUser, "topUserCount": fmt.Sprintf("%d", topUserCount),
		"peakHour": peakHour, "peakCount": fmt.Sprintf("%d", peakCount),
		"rootTries":    fmt.Sprintf("%d", rootTries),
		"trustedCount": fmt.Sprintf("%d", trustedCount),
		"unknownCount": fmt.Sprintf("%d", unknownCount),
		"pubkeyCount":  fmt.Sprintf("%d", pubkeyCount),
	}
}

func readSSHAuditForAnalysis() (sshAuditData, bool) {
	data := sshAuditData{}
	raw, err := os.ReadFile(securityAuditFilePath())
	if err != nil || json.Unmarshal(raw, &data) != nil {
		return sshAuditData{}, false
	}
	return data, true
}

// GET /api/security/analysis —— 日志取证分析（只读，数字实测 + 研判模板）
func securityAnalysisHandler(c *gin.Context) {
	cfg := loadSecurityConfig()
	data, ok := readSSHAuditForAnalysis()
	vars := securityEvidenceVars(&data)

	investigation := make([]gin.H, 0, len(cfg.Investigation))
	for _, s := range cfg.Investigation {
		ev := s.EvidenceTemplate
		if ok {
			ev = renderSecurityEvidence(s.EvidenceTemplate, vars)
		} else {
			ev = "等待采集器落盘，暂无实测证据"
		}
		investigation = append(investigation, gin.H{
			"id": s.ID, "title": s.Title, "method": s.Method,
			"evidence": ev, "conclusion": s.Conclusion,
		})
	}
	rootCause := make([]gin.H, 0, len(cfg.RootCause))
	for _, r := range cfg.RootCause {
		ev := r.EvidenceTemplate
		if ok {
			ev = renderSecurityEvidence(r.EvidenceTemplate, vars)
		} else {
			ev = "等待采集器落盘，暂无实测证据"
		}
		rootCause = append(rootCause, gin.H{
			"id": r.ID, "layer": r.Layer, "finding": r.Finding,
			"evidence": ev, "conclusion": r.Conclusion, "certainty": r.Certainty,
		})
	}
	// 预防措施直接复用加固清单（P0/P1/P2），与根因链同页展示，避免两处维护
	prevention := make([]gin.H, 0, len(cfg.Hardening))
	for _, h := range cfg.Hardening {
		prevention = append(prevention, gin.H{
			"id": h.ID, "title": h.Title, "priority": h.Priority,
			"risk": h.Risk, "command": h.Command, "verify": h.Verify,
		})
	}
	c.JSON(http.StatusOK, gin.H{
		"collectedAt":   data.CollectedAt,
		"stale":         !ok,
		"investigation": investigation,
		"rootCause":     rootCause,
		"prevention":    prevention,
		"evidence":      data.Evidence,
		"evidenceNote":  "原始日志经字段白名单重组展示，不含口令明文；次数/时段来自采集实测，研判措辞来自人工配置",
		"sourceFile":    securityAuditFilePath(),
		"configFile":    securityCfgPath,
	})
}

// GET /api/security/ssh —— 攻击态势总览（只读）
func securitySSHHandler(c *gin.Context) {
	path := securityAuditFilePath()
	cfg := loadSecurityConfig()
	data := sshAuditData{}
	stale := false
	if raw, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(raw, &data); err != nil {
			stale = true
		}
	} else {
		stale = true
	}
	if stale {
		// 无采集数据时返回空结构，页面显示"等待采集"，绝不编造数字
		data = sshAuditData{CollectedAt: "", Host: cfg.SourceHost}
	}
	// 兼容旧版采集文件缺失汇总字段的情况：用明细求和兜底，避免误显示 0
	if data.TotalFailed == 0 && len(data.TopAttackIps) == 0 && len(data.Hourly) > 0 {
		for _, h := range data.Hourly {
			data.TotalFailed += h.Count
		}
	}
	if data.TotalSuccess == 0 && len(data.SuccessIps) > 0 {
		for _, s := range data.SuccessIps {
			data.TotalSuccess += s.Count
		}
	}
	// 给攻击 IP 补归属地标签（人工核实的规划信息，与实测次数分开标注）
	for i := range data.TopAttackIps {
		data.TopAttackIps[i].Geo = cfg.IPGeo[data.TopAttackIps[i].IP]
		if data.TopAttackIps[i].Geo == "" {
			data.TopAttackIps[i].Geo = "归属地未核实"
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"data":           data,
		"geo":            cfg.IPGeo,
		"advice":         buildSecurityAdvice(&data),
		"sourceFile":     path,
		"configFile":     securityCfgPath,
		"stale":          stale,
		"activityFile":   securityActivityPath(),
		"auditFile":      auditFilePath(),
		"collectCommand": "python3 /opt/k8s-manager/scripts/collect_ssh_audit.py",
	})
}

// GET /api/security/playbook —— SRE 防护预案（只读）
func securityPlaybookHandler(c *gin.Context) {
	cfg := loadSecurityConfig()
	c.JSON(http.StatusOK, gin.H{
		"version":    cfg.Version,
		"note":       cfg.Note,
		"sourceHost": cfg.SourceHost,
		"hardening":  cfg.Hardening,
		"playbook":   cfg.Playbook,
		"configFile": securityCfgPath,
	})
}

// GET /api/security/activities —— 加固动作留痕
func securityActivitiesHandler(c *gin.Context) {
	if !requireAdminOrOperator(c) {
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"file":  securityActivityPath(),
		"audit": auditFilePath(),
		"items": readSecurityActivities(300),
	})
}

// POST /api/security/harden —— 登记一条加固动作（只登记，不执行任何系统变更）
func securityHardenCreate(c *gin.Context) {
	if !requireAdminOrOperator(c) {
		return
	}
	var req struct {
		HardeningID string `json:"hardeningId"`
		Note        string `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求格式错误"})
		return
	}
	cfg := loadSecurityConfig()
	title := req.HardeningID
	for _, h := range cfg.Hardening {
		if h.ID == req.HardeningID {
			title = h.Title
		}
	}
	id := fmt.Sprintf("HARDEN-%s", time.Now().Format("20060102-150405"))
	path := recordSecurityActivity(c, "登记加固措施", req.HardeningID,
		fmt.Sprintf("%s；备注：%s（仅登记，未执行系统变更）", title, req.Note), id)
	recordAudit(c, "登记加固措施", req.HardeningID, title)
	c.JSON(http.StatusOK, gin.H{
		"id": id, "activityFile": path, "auditFile": auditFilePath(),
		"message": "已登记加固措施；本系统不会自动执行封禁或改配置，请按预案人工实施后回填结果",
	})
}
