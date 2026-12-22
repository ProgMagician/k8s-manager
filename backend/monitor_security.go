package main

// =============================================================================
// 监控中心「安全与流量」能力层
//
// 设计边界（与安全防御中心保持一致）：
//   1. 只读聚合 Prometheus / node-exporter 实测指标 + SSH 审计落盘数据；
//   2. 判定阈值写在后端，前端只做展示，避免"前端拍脑袋算等级"；
//   3. 处置动作只登记留痕（audit.jsonl + monitor-activities.jsonl），
//      不在后端执行封禁、改配置、重启等任何系统变更。
// =============================================================================

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// 网络设备过滤：排除回环与各类虚拟网卡，只统计真实出口/隧道网卡，
// 否则 cali/veth 之间的 Pod 内流量会把数值放大几十倍，失去参考意义。
const netDevFilter = `device!~"lo|veth.*|cali.*|tunl0|docker.*|br-.*|nodelocaldns.*|dummy.*"`

// ---------- 1. 异常流量 ----------

type trafficNode struct {
	NodeName   string   `json:"nodeName"`
	IP         string   `json:"ip"`
	RxBps      float64  `json:"rxBps"`      // 入向字节/秒
	TxBps      float64  `json:"txBps"`      // 出向字节/秒
	RxErrPct   float64  `json:"rxErrPct"`   // 接收错误包占比 %
	TxDropPct  float64  `json:"txDropPct"`  // 发送丢包占比 %
	TcpEstab   float64  `json:"tcpEstab"`   // 已建立 TCP 连接数
	RetransPct float64  `json:"retransPct"` // TCP 重传率 %
	SpikeRatio float64  `json:"spikeRatio"` // 相对 1 小时基线的突增倍数
	IoUtil     float64  `json:"ioUtil"`     // 磁盘 IO 饱和度 %
	DiskReadBps  float64 `json:"diskReadBps"`  // 磁盘读吞吐 字节/秒
	DiskWriteBps float64 `json:"diskWriteBps"` // 磁盘写吞吐 字节/秒
	FdPct      float64  `json:"fdPct"`      // 文件描述符使用率 %
	Online     bool     `json:"online"`     // 采集是否可达（false 通常是节点关机）
	Level      string   `json:"level"`      // ok / warning / critical
	Reasons    []string `json:"reasons"`    // 触发异常的具体原因
}

// spikeMinBytes 是"流量突增"判定的绝对门槛：
// 低流量场景（如 30KB/s 涨到 110KB/s）倍数再高也属正常波动，不应报警。
// 只有入向速率本身超过 512KB/s（约 4Mbps）时，倍数才有参考意义。
const spikeMinBytes = 512 * 1024

// monitorTraffic GET /api/monitor/traffic —— 各节点流量与资源异常
func monitorTraffic(c *gin.Context) {
	queries := map[string]string{
		"rx": `sum by(instance)(rate(node_network_receive_bytes_total{job="node-exporter",` + netDevFilter + `}[5m]))`,
		"tx": `sum by(instance)(rate(node_network_transmit_bytes_total{job="node-exporter",` + netDevFilter + `}[5m]))`,
		// 基线：同样口径但取 1 小时平均再偏移 5 分钟，用来判断"当前是不是突然涨了"
		"rxBase": `sum by(instance)(rate(node_network_receive_bytes_total{job="node-exporter",` + netDevFilter + `}[1h] offset 5m))`,
		"err": `100 * sum by(instance)(rate(node_network_receive_errs_total{job="node-exporter",` + netDevFilter + `}[5m]))` +
			` / clamp_min(sum by(instance)(rate(node_network_receive_packets_total{job="node-exporter",` + netDevFilter + `}[5m])), 1)`,
		"drop": `100 * sum by(instance)(rate(node_network_transmit_drop_total{job="node-exporter",` + netDevFilter + `}[5m]))` +
			` / clamp_min(sum by(instance)(rate(node_network_transmit_packets_total{job="node-exporter",` + netDevFilter + `}[5m])), 1)`,
		"tcp":     `node_netstat_Tcp_CurrEstab{job="node-exporter"}`,
		"retrans": `100 * rate(node_netstat_Tcp_RetransSegs{job="node-exporter"}[5m]) / clamp_min(rate(node_netstat_Tcp_OutSegs{job="node-exporter"}[5m]), 1)`,
		// 取该节点最忙的一块盘作为 IO 饱和度
		"io": `max by(instance)(100 * rate(node_disk_io_time_seconds_total{job="node-exporter",device!~"loop.*|ram.*|sr.*"}[5m]))`,
		// 磁盘读/写吞吐（全盘求和），配合 IO 饱和度判断"IO 忙在哪"
		"diskRead":  `sum by(instance)(rate(node_disk_read_bytes_total{job="node-exporter",device!~"loop.*|ram.*|sr.*"}[5m]))`,
		"diskWrite": `sum by(instance)(rate(node_disk_written_bytes_total{job="node-exporter",device!~"loop.*|ram.*|sr.*"}[5m]))`,
		"fd": `100 * node_filefd_allocated{job="node-exporter"} / clamp_min(node_filefd_maximum{job="node-exporter"}, 1)`,
		"up": `up{job="node-exporter"}`,
	}
	values := map[string]map[string]float64{}
	var firstErr error
	for k, expr := range queries {
		v, err := promQuery(expr)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		values[k] = v
	}
	if len(values["up"]) == 0 && firstErr != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": firstErr.Error()})
		return
	}

	names := nodeNameMap()
	items := make([]trafficNode, 0, len(values["up"]))
	for inst := range values["up"] {
		ip := strings.Split(inst, ":")[0]
		name := names[ip]
		if name == "" {
			name = ip
		}
		rx := values["rx"][inst]
		base := values["rxBase"][inst]
		spike := 0.0
		// 基线过小（<1KB/s）时突增倍数没有意义，避免出现 999 倍噪声
		if base >= 1024 {
			spike = rx / base
		}
		n := trafficNode{
			NodeName: name, IP: ip,
			RxBps: rx, TxBps: values["tx"][inst],
			RxErrPct: values["err"][inst], TxDropPct: values["drop"][inst],
			TcpEstab: values["tcp"][inst], RetransPct: values["retrans"][inst],
			SpikeRatio: spike, IoUtil: values["io"][inst],
			DiskReadBps: values["diskRead"][inst], DiskWriteBps: values["diskWrite"][inst],
			FdPct: values["fd"][inst],
			Online: values["up"][inst] == 1,
			Level:  "ok", Reasons: []string{},
		}
		// 采集不可达的节点（通常是主动关机）不打异常等级，避免"天天报警"；
		// 前端单独用"离线"标签展示，不计入异常节点数。
		if n.Online {
			judgeTraffic(&n)
		}
		items = append(items, n)
	}
	sort.Slice(items, func(i, j int) bool {
		// 异常节点排前面，同等级按入口流量降序
		if items[i].Level != items[j].Level {
			return trafficRank(items[i].Level) > trafficRank(items[j].Level)
		}
		return items[i].RxBps > items[j].RxBps
	})

	abnormal, totalRx, totalTx, maxSpike := 0, 0.0, 0.0, 0.0
	for _, n := range items {
		if n.Level != "ok" {
			abnormal++
		}
		totalRx += n.RxBps
		totalTx += n.TxBps
		if n.SpikeRatio > maxSpike {
			maxSpike = n.SpikeRatio
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"items":      items,
		"total":      len(items),
		"abnormal":   abnormal,
		"totalRxBps": totalRx,
		"totalTxBps": totalTx,
		"maxSpike":   maxSpike,
		"baseline":   "当前 5 分钟速率对比前 1 小时均值（偏移 5 分钟）",
		"thresholds": gin.H{
			"spike":   gin.H{"warning": 3, "critical": 5},
			"errPct":  gin.H{"warning": 1, "critical": 5},
			"retrans": gin.H{"warning": 1, "critical": 3},
			"tcp":     gin.H{"warning": 2000, "critical": 5000},
			"ioUtil":  gin.H{"warning": 90, "critical": 98},
			"fdPct":   gin.H{"warning": 85, "critical": 95},
		},
	})
}

func trafficRank(level string) int {
	switch level {
	case "critical":
		return 3
	case "warning":
		return 2
	default:
		return 1
	}
}

// judgeTraffic 依据阈值给节点打等级并记录原因（阈值与返回的 thresholds 保持一致）
func judgeTraffic(n *trafficNode) {
	add := func(lv, reason string) {
		n.Reasons = append(n.Reasons, reason)
		if trafficRank(lv) > trafficRank(n.Level) {
			n.Level = lv
		}
	}
	// 突增必须同时满足"倍数够大"和"绝对流量够大"，否则低流量场景会持续误报
	if n.RxBps >= spikeMinBytes {
		if n.SpikeRatio >= 5 {
			add("critical", fmt.Sprintf("入向流量较基线突增 %.1f 倍（%.2f MB/s）", n.SpikeRatio, n.RxBps/1048576))
		} else if n.SpikeRatio >= 3 {
			add("warning", fmt.Sprintf("入向流量较基线升高 %.1f 倍（%.2f MB/s）", n.SpikeRatio, n.RxBps/1048576))
		}
	}
	if n.RxErrPct >= 5 {
		add("critical", fmt.Sprintf("接收错误包占比 %.1f%%", n.RxErrPct))
	} else if n.RxErrPct >= 1 {
		add("warning", fmt.Sprintf("接收错误包占比 %.1f%%", n.RxErrPct))
	}
	if n.TxDropPct >= 5 {
		add("critical", fmt.Sprintf("发送丢包占比 %.1f%%", n.TxDropPct))
	} else if n.TxDropPct >= 1 {
		add("warning", fmt.Sprintf("发送丢包占比 %.1f%%", n.TxDropPct))
	}
	if n.RetransPct >= 3 {
		add("critical", fmt.Sprintf("TCP 重传率 %.1f%%", n.RetransPct))
	} else if n.RetransPct >= 1 {
		add("warning", fmt.Sprintf("TCP 重传率 %.1f%%", n.RetransPct))
	}
	if n.TcpEstab >= 5000 {
		add("critical", fmt.Sprintf("TCP 连接数 %d，疑似连接洪泛", int(n.TcpEstab)))
	} else if n.TcpEstab >= 2000 {
		add("warning", fmt.Sprintf("TCP 连接数 %d 偏高，疑似连接洪泛", int(n.TcpEstab)))
	}
	if n.IoUtil >= 98 {
		add("critical", fmt.Sprintf("磁盘 IO 饱和度 %.0f%%", n.IoUtil))
	} else if n.IoUtil >= 90 {
		add("warning", fmt.Sprintf("磁盘 IO 饱和度 %.0f%%", n.IoUtil))
	}
	if n.FdPct >= 95 {
		add("critical", fmt.Sprintf("文件描述符使用率 %.0f%%", n.FdPct))
	} else if n.FdPct >= 85 {
		add("warning", fmt.Sprintf("文件描述符使用率 %.0f%%", n.FdPct))
	}
}

// ---------- 2. 服务器被攻击态势 ----------

type attackSignal struct {
	Name   string `json:"name"`   // 信号名称
	Value  string `json:"value"`  // 实测值
	Level  string `json:"level"`  // ok / warning / critical
	Detail string `json:"detail"` // 说明
}

// monitorAttack GET /api/monitor/attack —— 攻击态势（SSH 审计 + 网络层洪泛信号）
func monitorAttack(c *gin.Context) {
	data := sshAuditData{}
	stale := false
	if raw, err := os.ReadFile(securityAuditFilePath()); err == nil {
		if err := json.Unmarshal(raw, &data); err != nil {
			stale = true
		}
	} else {
		stale = true
	}
	cfg := loadSecurityConfig()
	if stale {
		data = sshAuditData{Host: cfg.SourceHost}
	}
	// 归属地：配置文件里人工核实的标签，未核实的如实标注，不猜
	for i := range data.TopAttackIps {
		if data.TopAttackIps[i].Geo == "" {
			g := cfg.IPGeo[data.TopAttackIps[i].IP]
			if g == "" {
				g = "归属地未核实"
			}
			data.TopAttackIps[i].Geo = g
		}
	}

	// 最近 1 小时失败次数（hourly 的 key 是 "00".."23"）
	curHour := fmt.Sprintf("%02d", time.Now().Hour())
	recentFailed := 0
	for _, h := range data.Hourly {
		if h.Hour == curHour || h.Hour == strings.TrimLeft(curHour, "0") {
			recentFailed = h.Count
		}
	}

	// 网络层补充信号：SYN Cookie / accept 队列溢出 / TCP 连接数
	synRate, _ := promQuery(`sum(rate(node_netstat_TcpExt_SyncookiesSent[5m]))`)
	listenDrop, _ := promQuery(`sum(rate(node_netstat_TcpExt_ListenDrops[5m]))`)
	listenOver, _ := promQuery(`sum(rate(node_netstat_TcpExt_ListenOverflows[5m]))`)
	tcpEstab, _ := promQuery(`node_netstat_Tcp_CurrEstab{job="node-exporter"}`)
	var synTotal, dropTotal, overTotal float64
	for _, v := range synRate {
		synTotal += v
	}
	for _, v := range listenDrop {
		dropTotal += v
	}
	for _, v := range listenOver {
		overTotal += v
	}
	floodNodes := make([]string, 0)
	names := nodeNameMap()
	for inst, v := range tcpEstab {
		if v >= 2000 {
			name := names[strings.Split(inst, ":")[0]]
			if name == "" {
				name = inst
			}
			floodNodes = append(floodNodes, fmt.Sprintf("%s（%d 连接）", name, int(v)))
		}
	}
	sort.Strings(floodNodes)

	// 未登记来源的成功登录（真正需要人工确认的风险）
	untrustedSuccess := 0
	for _, s := range data.SuccessIps {
		if !s.Trusted {
			untrustedSuccess += s.Count
		}
	}

	level := "ok"
	bump := func(lv string) {
		if trafficRank(lv) > trafficRank(level) {
			level = lv
		}
	}
	signals := make([]attackSignal, 0, 8)
	addSignal := func(name, value, lv, detail string) {
		signals = append(signals, attackSignal{Name: name, Value: value, Level: lv, Detail: detail})
		bump(lv)
	}

	if stale {
		addSignal("SSH 审计数据", "等待采集", "ok", "未读取到 ssh-audit.json，页面数字将在采集器运行后出现，此处不填充估算值")
	} else {
		lv := "ok"
		if recentFailed >= 50 {
			lv = "critical"
		} else if recentFailed >= 10 {
			lv = "warning"
		}
		addSignal("近 1 小时失败登录", strconv.Itoa(recentFailed), lv, "同一小时内的 SSH 认证失败次数，来自 /var/log/secure 实测")
		addSignal("累计失败登录", strconv.Itoa(data.TotalFailed), "ok", "采集窗口内的失败总数，用于判断攻击是否长期持续")
		addSignal("累计成功登录", strconv.Itoa(data.TotalSuccess), "ok", "成功登录不代表失陷，需结合来源 IP 是否可信")
		if untrustedSuccess > 0 {
			addSignal("未登记来源成功登录", strconv.Itoa(untrustedSuccess), "critical", "存在不在白名单内的成功登录，必须立即人工核实（本系统不代为处置）")
		}
		if len(data.TopAttackIps) > 0 {
			top := data.TopAttackIps[0]
			// 历史累计的攻击源不等于"当前正在被打"：只有本小时失败数仍然偏高才计为警告，
			// 否则只作为参考信息展示，避免综合态势长期停留在"关注"造成告警疲劳。
			lv := "ok"
			note := "归属地：" + top.Geo + "；次数为采集窗口累计，归属地为人工核实标签"
			if recentFailed >= 10 {
				lv = "warning"
				note = "本小时仍在持续攻击；" + note
			}
			addSignal("最高频攻击源", fmt.Sprintf("%s / %d 次", top.IP, top.Count), lv, note)
		}
	}

	synLv := "ok"
	if synTotal >= 10 {
		synLv = "critical"
	} else if synTotal >= 1 {
		synLv = "warning"
	}
	addSignal("SYN Cookie 发送速率", fmt.Sprintf("%.2f /s", synTotal), synLv,
		"内核发送 SYN Cookie 说明正在承受 SYN Flood；持续大于 1/s 需要关注")

	listenLv := "ok"
	if dropTotal > 0 || overTotal > 0 {
		listenLv = "warning"
	}
	addSignal("Accept 队列溢出", fmt.Sprintf("%.2f /s", dropTotal+overTotal), listenLv,
		"ListenDrops + ListenOverflows：连接来不及被 accept 时会增长，常见于突发连接洪泛")

	if len(floodNodes) > 0 {
		addSignal("TCP 连接数异常", strings.Join(floodNodes, "；"), "warning", "单节点已建立连接数 ≥2000，需排查是否为正常业务还是连接洪泛")
	}

	c.JSON(http.StatusOK, gin.H{
		"level":      level,
		"stale":      stale,
		"host":       data.Host,
		"collectedAt": data.CollectedAt,
		"recentFailed": recentFailed,
		"totalFailed":  data.TotalFailed,
		"totalSuccess": data.TotalSuccess,
		"signals":      signals,
		"topIps":       data.TopAttackIps,
		"topUsers":     data.TopUsernames,
		"hourly":       data.Hourly,
		"sourceFile":   securityAuditFilePath(),
	})
}

// ---------- 3. 处置留痕 ----------

// monitorActivity 是监控中心的处置记录，与平台审计分开存一份，便于页面按业务维度回溯。
type monitorActivity struct {
	Time     string `json:"time"`
	Username string `json:"username"`
	Role     string `json:"role"`
	Action   string `json:"action"`
	Target   string `json:"target"`
	Detail   string `json:"detail"`
	ID       string `json:"id"`
}

var monitorActivityMu sync.Mutex

func monitorActivityPath() string {
	if p := os.Getenv("K8M_MONITOR_LOG"); p != "" {
		return p
	}
	p := "/opt/k8s-manager/monitor-activities.jsonl"
	if _, err := os.Stat(filepath.Dir(p)); err != nil {
		return filepath.Join(os.TempDir(), "k8s-manager-monitor-activities.jsonl")
	}
	return p
}

func recordMonitorActivity(c *gin.Context, action, target, detail, id string) string {
	entry := monitorActivity{
		Time: time.Now().Format(time.RFC3339), Username: c.GetString("username"),
		Role: c.GetString("role"), Action: action, Target: target, Detail: detail, ID: id,
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return ""
	}
	path := monitorActivityPath()
	monitorActivityMu.Lock()
	defer monitorActivityMu.Unlock()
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

func readMonitorActivities(limit int) []monitorActivity {
	items := make([]monitorActivity, 0)
	f, err := os.Open(monitorActivityPath())
	if err != nil {
		return items
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	for dec.More() {
		var e monitorActivity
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

// ---------- 4. 监控历史快照（每 15 分钟一条，由 collect_monitor_snapshot.py 落盘） ----------

// monitorSnapshot 是一条 15 分钟监控快照记录
type monitorSnapshot struct {
	Time         string         `json:"time"`         // 采集时间 ISO 格式
	TotalFailed  int            `json:"totalFailed"`  // SSH 累计失败登录
	TotalSuccess int            `json:"totalSuccess"` // SSH 累计成功登录
	FailedDelta  int            `json:"failedDelta"`  // 相对上一条快照新增的失败登录（15 分钟增量）
	SuccessDelta int            `json:"successDelta"` // 相对上一条快照新增的成功登录
	TcpEstab     int            `json:"tcpEstab"`     // 集群 TCP 已建立连接总数
	TcpByNode    map[string]int `json:"tcpByNode"`    // 各节点 TCP 已建立连接数
	SynRate      float64        `json:"synRate"`      // SYN Cookie 发送速率
	ListenDrop   float64        `json:"listenDrop"`   // Accept 队列溢出速率
}

// monitorSnapshotPath 返回快照 jsonl 路径，允许环境变量覆盖便于测试
func monitorSnapshotPath() string {
	if p := os.Getenv("MONITOR_SNAPSHOT_FILE"); p != "" {
		return p
	}
	return "/opt/k8s-manager/data/monitor-snapshots.jsonl"
}

// monitorSnapshots GET /api/monitor/snapshots —— 读取 15 分钟历史快照，按时间正序返回供趋势图使用
// query: limit=条数（默认 96 = 24 小时 × 4 条/小时；上限 672 = 7 天）
func monitorSnapshots(c *gin.Context) {
	limit := 96
	if v := c.Query("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 672 {
		limit = 672
	}
	items := make([]monitorSnapshot, 0, limit)
	f, err := os.Open(monitorSnapshotPath())
	if err != nil {
		// 文件还不存在（采集器首次尚未运行）时返回空数组，前端显示"等待采集"，不当成错误
		c.JSON(http.StatusOK, gin.H{"items": items, "source": monitorSnapshotPath(), "intervalMin": 15})
		return
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	for dec.More() {
		var s monitorSnapshot
		if err := dec.Decode(&s); err != nil {
			break // 跳过坏行后续
		}
		items = append(items, s)
	}
	// jsonl 是追加写，天然按时间正序；只取最后 limit 条
	if len(items) > limit {
		items = items[len(items)-limit:]
	}
	lastAt := ""
	if len(items) > 0 {
		lastAt = items[len(items)-1].Time
	}
	c.JSON(http.StatusOK, gin.H{
		"items":       items,
		"lastAt":      lastAt,
		"count":       len(items),
		"source":      monitorSnapshotPath(),
		"intervalMin": 15,
	})
}

// monitorHandleCreate POST /api/monitor/handle —— 登记一条监控处置动作
// 允许的动作白名单：动作只是"打标签/写备注"，不触发任何系统变更。
func monitorHandleCreate(c *gin.Context) {
	if !requireAdminOrOperator(c) {
		return
	}
	var req struct {
		Target string `json:"target"`
		Action string `json:"action"`
		Note   string `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求格式错误"})
		return
	}
	allowed := map[string]bool{
		"标记已处理": true,
		"标记观察中": true,
		"申请静默建议": true,
		"生成处置建议": true,
	}
	if !allowed[req.Action] {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的动作，仅允许：标记已处理/标记观察中/申请静默建议/生成处置建议"})
		return
	}
	if strings.TrimSpace(req.Target) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少处置对象"})
		return
	}
	id := fmt.Sprintf("MON-%s", time.Now().Format("20060102-150405"))
	detail := fmt.Sprintf("%s；对象：%s；备注：%s（仅登记，未执行任何系统变更）", req.Action, req.Target, req.Note)
	path := recordMonitorActivity(c, req.Action, req.Target, detail, id)
	recordAudit(c, req.Action, req.Target, detail)
	c.JSON(http.StatusOK, gin.H{
		"id": id, "activityFile": path, "auditFile": auditFilePath(),
		"message": "已登记处置动作并留痕；本系统不会自动封禁/改配置，请按预案人工执行",
	})
}

// ---------- 4. 事件时间线（只读聚合） ----------

type monitorEvent struct {
	Time   string `json:"time"`
	Type   string `json:"type"`
	Actor  string `json:"actor"`
	Target string `json:"target"`
	Detail string `json:"detail"`
	Source string `json:"source"`
}

// monitorEvents GET /api/monitor/events —— 把告警、加固、处置、平台审计汇成一条时间线
func monitorEvents(c *gin.Context) {
	items := make([]monitorEvent, 0, 200)

	// 4.1 当前 firing 告警（实时）
	var resp struct {
		Data struct {
			Alerts []struct {
				Labels      map[string]string `json:"labels"`
				Annotations map[string]string `json:"annotations"`
				StartsAt    string            `json:"startsAt"`
			} `json:"alerts"`
		} `json:"data"`
	}
	if err := doProm("/api/v1/alerts", nil, &resp); err == nil {
		for _, a := range resp.Data.Alerts {
			items = append(items, monitorEvent{
				Time: a.StartsAt, Type: "告警",
				Actor: "Prometheus", Target: a.Labels["alertname"],
				Detail: a.Annotations["summary"] + " " + a.Labels["instance"],
				Source: "prometheus",
			})
		}
	}

	// 4.2 安全加固登记
	for _, s := range readSecurityActivities(120) {
		items = append(items, monitorEvent{
			Time: s.Time, Type: "安全加固", Actor: s.Username,
			Target: s.Target, Detail: s.Detail, Source: "security",
		})
	}

	// 4.3 监控处置登记
	for _, m := range readMonitorActivities(120) {
		items = append(items, monitorEvent{
			Time: m.Time, Type: "监控处置", Actor: m.Username,
			Target: m.Target, Detail: m.Detail, Source: "monitor",
		})
	}

	// 4.4 平台审计（只取最近 80 条，避免全量扫描拖慢页面）
	if raw, err := os.Open(auditFilePath()); err == nil {
		defer raw.Close()
		dec := json.NewDecoder(raw)
		auditItems := make([]AuditEntry, 0)
		for dec.More() {
			var e AuditEntry
			if err := dec.Decode(&e); err != nil {
				break
			}
			auditItems = append(auditItems, e)
		}
		if len(auditItems) > 80 {
			auditItems = auditItems[len(auditItems)-80:]
		}
		for _, e := range auditItems {
			items = append(items, monitorEvent{
				Time: e.Time, Type: "平台操作", Actor: e.Username,
				Target: e.Target, Detail: e.Action + " " + e.Path + " " + e.Detail,
				Source: "audit",
			})
		}
	}

	sort.Slice(items, func(i, j int) bool { return items[i].Time > items[j].Time })
	total := len(items)
	if len(items) > 200 {
		items = items[:200]
	}
	c.JSON(http.StatusOK, gin.H{
		"items": items, "total": total,
		"files": gin.H{
			"audit":    auditFilePath(),
			"security": securityActivityPath(),
			"monitor":  monitorActivityPath(),
		},
	})
}
