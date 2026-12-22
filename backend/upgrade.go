package main

// ============================================================
// upgrade.go —— 集群升级助手模块
// 能力：
//   1) GET  /api/upgrade/plan        版本知识库 + 升级步骤 + 变更点 + 回滚方案 + 内置脚本
//   2) GET  /api/upgrade/assessment  升级前实时评估（节点/etcd/磁盘/证书/弃用 API/Pod）
//   3) GET  /api/upgrade/export      导出完整升级方案 Markdown（评估结果 + 方案 + 脚本）
//   4) POST /api/backup/run          组件备份执行（etcd 快照 / 证书配置）
//   5) GET  /api/backup/list         备份文件列表
// 安全设计（新人须知）：
//   升级本身是高危操作，平台【不自动执行升级命令】，只做评估、方案导出与备份；
//   升级命令以带注释的脚本形式展示，由管理员复制到服务器人工执行。
//   备份是"自动执行"的（低风险、幂等），执行走 SSH（master01 对节点免密）。
// ============================================================

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ---------- 版本知识库 ----------

// versionNote 一个目标版本的配置变化说明
type versionNote struct {
	Version     string   `json:"version"`     // 目标版本
	From        string   `json:"from"`        // 允许从哪个次版本直接升级（kubeadm 不支持跳版本）
	Etcd        string   `json:"etcd"`        // etcd 版本要求
	Runtime     string   `json:"runtime"`     // 容器运行时要求
	ApiChanges  []string `json:"apiChanges"`  // API/配置变化（升级前必查项）
	Notes       []string `json:"notes"`       // 其他注意事项
}

// upgradeTargets 版本知识库。以官方 Release Notes 为准，这里收录对本集群升级
// 有实际影响的关键项；v1.30 只列通用项，等真正升到 1.29 后再补充细节。
var upgradeTargets = []versionNote{
	{
		Version: "v1.28", From: "v1.27",
		Etcd:    "3.5.7+（本集群 3.5.x 满足）",
		Runtime: "containerd ≥ 1.6（CRI v1；本集群 containerd 1.7.x 满足）",
		ApiChanges: []string{
			"kubeadm 强制校验 kubelet cgroupDriver 与容器运行时一致（kubeadm-config.yaml 中如有 cgroupDriver: systemd 必须与实际一致）",
			"原生 Sidecar 容器进入 beta 并默认开启（Job/CronJob 语义有细微变化）",
			"kube-proxy 新增 nftables 后端（beta，默认仍 iptables，本集群无需改动）",
		},
		Notes: []string{
			"升级命令: kubeadm upgrade apply v1.28.x（leader master）/ kubeadm upgrade pull（其他 master）",
			"先升级全部控制面，再逐台 drain → 升 kubelet/kubectl → uncordon worker",
		},
	},
	{
		Version: "v1.29", From: "v1.28",
		Etcd:    "3.5.10+",
		Runtime: "containerd ≥ 1.6",
		ApiChanges: []string{
			"移除 flowcontrol.apiserver.k8s.io/v1beta2（APIService/CRD 存量检查已内置到评估项）",
			"kubelet 移除 --container-runtime 命令行标志（配置文件中显式配置的需删除，kubeadm 1.29 生成的配置已不含）",
			"csidrivers.storage.k8s.io 等若干 API 由 beta 转 stable，存量 YAML 若写死 beta 版本可平滑兼容",
		},
		Notes: []string{
			"必须先完成 v1.28 升级才能升 v1.29（kubeadm 不支持跳次版本）",
			"etcd 3.5.10 修复了已知快照兼容问题，升级前建议重做一次 etcd 快照",
		},
	},
	{
		Version: "v1.30", From: "v1.29",
		Etcd:    "3.5.12+",
		Runtime: "containerd ≥ 1.6",
		ApiChanges: []string{
			"升级前逐条核对官方 API 弃用清单（https://kubernetes.io/docs/reference/using-api/deprecation-guide/）",
		},
		Notes: []string{
			"当前集群 v1.27 升到 v1.30 需逐级执行 v1.28→v1.29→v1.30 三轮，每轮之间完整备份一次",
			"CNI（calico）与 CRI 版本兼容性先在测试环境验证",
		},
	},
}

// upgradeSteps 升级步骤（带注释的完整命令序列）
type upgradeStep struct {
	Title string `json:"title"`  // 步骤名
	Detail string `json:"detail"` // 命令 + 注释
}

var upgradeSteps = []upgradeStep{
	{Title: "1. 全量备份", Detail: `bash /root/cluster-ops/preflight_check.sh      # 升级前体检，FAIL 项清零才继续
bash /root/cluster-ops/backup_etcd.sh           # etcd 快照
bash /root/cluster-ops/backup_certs_config.sh   # 证书/配置/manifests 打包`},
	{Title: "2. 升级 kubeadm（master01，先改 yum 锁版本）", Detail: `# 官方 yum 源已配置在 /etc/yum.repos.d/kubernetes.repo（假设已有）
yum install -y kubeadm-1.28.* --disableexcludes=kubernetes
kubeadm version                                  # 确认版本`},
	{Title: "3. 升级控制面（逐台 master，间隔观察）", Detail: `# leader 上执行（本集群 leader=master02 时先在 leader apply，其他节点用 pull）
kubeadm upgrade plan                             # 预检 + 显示可升级版本
kubeadm upgrade apply v1.28.x                    # leader 节点（会自动升级 etcd 静态 Pod）
# 其他 master:
kubeadm upgrade node                             # 非 leader master 用 node 子命令`},
	{Title: "4. 升级 kubelet 与 kubectl（每台节点）", Detail: `yum install -y kubelet-1.28.* kubectl-1.28.* --disableexcludes=kubernetes
systemctl daemon-reload && systemctl restart kubelet`},
	{Title: "5. 逐台升级 worker", Detail: `kubectl drain k8s-node01 --ignore-daemonsets --delete-emptydir-data
# SSH 到 node01 执行第 2、4 步的 yum/kubeadm 命令（worker 用 kubeadm upgrade node）
kubectl uncordon k8s-node01`},
	{Title: "6. 验证", Detail: `kubectl get nodes                                 # 全部 Ready 且版本一致
kubectl -n kube-system get pods | grep -v Running  # 控制面 Pod 正常
kubectl get apiservice | grep -v True              # APIService 全部可用`},
}

var rollbackSteps = []upgradeStep{
	{Title: "回滚前提", Detail: `kubeadm 【不支持降级】。回滚 = 用备份把控制面恢复到升级前状态，
因此备份必须先于升级完成。回滚期间集群不可用，属于灾难恢复操作。`},
	{Title: "1. 恢复证书与配置", Detail: `tar -xzf /opt/cluster-backups/config/k8s-config-<升级前时间戳>.tar.gz -C /
# 解包会覆盖 /etc/kubernetes 下的 pki/manifests/conf，静态 Pod 会被 kubelet 自动按旧清单重建`},
	{Title: "2. 恢复 etcd 数据", Detail: `ETCDCTL_API=3 etcdctl snapshot restore /opt/cluster-backups/etcd/snapshot-<ts>.db \
  --data-dir=/var/lib/etcd-restore
mv /var/lib/etcd /var/lib/etcd-broken && mv /var/lib/etcd-restore /var/lib/etcd
# 依次在三台 master 上执行后，etcd 静态 Pod 自动重启，控制面回到旧版本数据`},
	{Title: "3. 降级二进制（与快照版本一致）", Detail: `yum downgrade -y kubeadm-1.27.* kubelet-1.27.* kubectl-1.27.* --disableexcludes=kubernetes
systemctl restart kubelet`},
	{Title: "4. 验证回滚结果", Detail: `kubectl get nodes && kubectl get pods -A | grep -vE 'Running|Completed'`},
}

// builtinScripts 平台内置的运维脚本（与 cluster-upgrade/scripts/ 目录内容一致）
var builtinScripts = []map[string]string{
	{"name": "preflight_check.sh", "desc": "升级前体检：节点/磁盘/etcd/证书/弃用API/Pod 七项检查", "content": scriptPreflight},
	{"name": "backup_etcd.sh", "desc": "etcd 数据快照（升级前必做）", "content": scriptEtcdBackup},
	{"name": "backup_certs_config.sh", "desc": "证书/kubeadm 配置/静态 Pod 清单打包", "content": scriptCertsBackup},
}

// 脚本正文（保持与 cluster-upgrade/scripts/ 下文件同步；详细注释见源码文件）
var scriptPreflight = `#!/bin/bash
# 升级前体检（在 master01 执行）: 节点状态/磁盘水位/etcd健康/证书/不健康Pod/弃用API/kubeadm预检
# 完整版见服务器 /root/cluster-ops/preflight_check.sh
PASS=0; WARN=0; FAIL=0
ok(){ echo "  [OK ] $1"; PASS=$((PASS+1)); }
warn(){ echo "  [WARN] $1"; WARN=$((WARN+1)); }
fail(){ echo "  [FAIL] $1"; FAIL=$((FAIL+1)); }

READY=$(kubectl get nodes 2>/dev/null | grep -c ' Ready' || true)
TOTAL=$(kubectl get nodes --no-headers 2>/dev/null | wc -l)
[ "$READY" -eq "$TOTAL" ] && ok "全部节点 Ready($READY/$TOTAL)" || fail "存在 NotReady 节点($READY/$TOTAL)"

for h in 129 131 132 130; do
  P=$(ssh root@192.0.2.$h "df -h / | awk 'NR==2{print int(\$5)}'" 2>/dev/null || echo "?")
  [ "$P" = "?" ] && warn "$h 磁盘未知" || { [ "$P" -lt 80 ] && ok "$h 磁盘${P}%" || fail "$h 磁盘${P}%≥80%"; }
done
kubectl -n kube-system exec etcd-k8s-master01 -- etcdctl endpoint health --cluster \
  --cacert=/etc/kubernetes/pki/etcd/ca.crt --cert=/etc/kubernetes/pki/etcd/server.crt \
  --key=/etc/kubernetes/pki/etcd/server.key >/dev/null 2>&1 \
  && ok "etcd 全 healthy" || fail "etcd 不健康"
kubeadm certs check-expiration 2>/dev/null | grep -qE 'FAILED|WARNING' && warn "证书即将过期" || ok "证书充足"
BAD=$(kubectl get pods -A --field-selector=status.phase!=Running,status.phase!=Succeeded --no-headers 2>/dev/null | wc -l)
[ "$BAD" -eq 0 ] && ok "无不健康Pod" || warn "$BAD 个不健康 Pod"
echo "汇总: OK=$PASS WARN=$WARN FAIL=$FAIL"; [ "$FAIL" -eq 0 ] || echo "存在 FAIL 项，禁止升级！"`

var scriptEtcdBackup = `#!/bin/bash
# etcd 快照（原理: etcd 静态 Pod 挂载宿主机 /var/lib/etcd，容器内快照即宿主机文件）
set -e; TS=$(date +%Y%m%d-%H%M%S); BK=/opt/cluster-backups/etcd
SNAP=/var/lib/etcd/snapshot-${TS}.db; mkdir -p $BK
C="--cacert=/etc/kubernetes/pki/etcd/ca.crt --cert=/etc/kubernetes/pki/etcd/server.crt --key=/etc/kubernetes/pki/etcd/server.key"
kubectl -n kube-system exec etcd-k8s-master01 -- sh -c "ETCDCTL_API=3 etcdctl --endpoints=127.0.0.1:2379 $C snapshot save $SNAP"
kubectl -n kube-system exec etcd-k8s-master01 -- sh -c "ETCDCTL_API=3 etcdctl $C snapshot status $SNAP"
cp /var/lib/etcd/snapshot-${TS}.db $BK/ && rm -f /var/lib/etcd/snapshot-${TS}.db
echo "备份完成: $BK/snapshot-${TS}.db"`

var scriptCertsBackup = `#!/bin/bash
# 证书/配置/manifests 打包（tar 只读打包对静态 Pod 目录安全）
set -e; TS=$(date +%Y%m%d-%H%M%S); BK=/opt/cluster-backups/config; mkdir -p $BK
[ -f /etc/kubeadm/kubeadm-config.yaml ] || { mkdir -p /etc/kubeadm; \
  kubectl -n kube-system get cm kubeadm-config -o jsonpath='{.data.ClusterConfiguration}' > /etc/kubeadm/kubeadm-config.yaml; }
tar -czf $BK/k8s-config-${TS}.tar.gz -C / etc/kubernetes/pki etc/kubernetes/*.conf \
  etc/kubernetes/manifests etc/kubeadm/kubeadm-config.yaml 2>/dev/null || true
echo "备份完成: $BK/k8s-config-${TS}.tar.gz"`

// ---------- HTTP 处理器 ----------

// upgradePlan 版本知识库 + 步骤 + 脚本
func upgradePlan(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"targets":  upgradeTargets,
		"steps":    upgradeSteps,
		"rollback": rollbackSteps,
		"scripts":  builtinScripts,
	})
}

// upgradeAssessment 升级前实时评估。每项检查返回 pass/warn/fail + 说明。
func upgradeAssessment(c *gin.Context) {
	type item struct {
		Name   string `json:"name"`
		Result string `json:"result"` // pass / warn / fail
		Detail string `json:"detail"`
	}
	items := []item{}
	add := func(name, result, detail string) { items = append(items, item{name, result, detail}) }

	// 1. 当前版本与可升级路径
	ver := "unknown"
	if v, err := getClients(); err == nil {
		if sv, e := v.Discovery.ServerVersion(); e == nil {
			ver = sv.GitVersion
		}
	}
	minor := ""
	if len(ver) > 4 && ver[0] == 'v' {
		parts := strings.Split(ver[1:], ".")
		if len(parts) >= 2 {
			minor = parts[1]
		}
	}
	add("当前版本", "pass", "集群当前版本 "+ver)
	// kubeadm 不支持跳次版本：只有当前次版本 +1 的目标可选
	// minor 取的是次版本数字（如 1.27.6 → "27"），拼回完整次版本号 "v1.27" 再比较
	validTargets := []string{}
	for _, t := range upgradeTargets {
		if t.From == "v1."+minor {
			validTargets = append(validTargets, t.Version)
		}
	}
	if len(validTargets) > 0 {
		add("升级路径", "pass", "当前可直接升级到 "+strings.Join(validTargets, ", ")+"（kubeadm 不支持跳次版本，1.27→1.29 需先升 1.28）")
	} else {
		add("升级路径", "warn", "未匹配到直接可达目标，请核对版本知识库")
	}

	// 2. 节点 Ready（后端复用 K8s client）
	cl, err := getClients()
	if err == nil {
		nodes, e := cl.Clientset.CoreV1().Nodes().List(c.Request.Context(), metav1.ListOptions{})
		if e == nil {
			ready, total := 0, len(nodes.Items)
			for _, n := range nodes.Items {
				for _, cond := range n.Status.Conditions {
					if cond.Type == "Ready" && cond.Status == "True" {
						ready++
					}
				}
			}
			if ready == total && total > 0 {
				add("节点状态", "pass", fmt.Sprintf("全部 %d 个节点 Ready", total))
			} else {
				add("节点状态", "fail", fmt.Sprintf("%d/%d Ready，有节点 NotReady 时禁止升级", ready, total))
			}
		}
		// 3. 不健康 Pod
		pods, e := cl.Clientset.CoreV1().Pods("").List(c.Request.Context(), metav1.ListOptions{})
		if e == nil {
			bad := 0
			for _, p := range pods.Items {
				if p.Status.Phase != "Running" && p.Status.Phase != "Succeeded" {
					bad++
				}
			}
			if bad == 0 {
				add("工作负载", "pass", "无不健康 Pod")
			} else {
				add("工作负载", "warn", fmt.Sprintf("%d 个 Pod 非 Running/Succeeded，升级期间难区分新老问题", bad))
			}
		}
		// 4. 弃用 API 存量（升级 v1.29 前要确认 flowcontrol v1beta2）
		groups, e := cl.Discovery.ServerGroups()
		if e == nil {
			found := false
			for _, g := range groups.Groups {
				if g.Name == "flowcontrol.apiserver.k8s.io" {
					for _, v := range g.Versions {
						if v.Version == "v1beta2" {
							found = true
						}
					}
				}
			}
			if found {
				add("弃用 API", "warn", "存在 flowcontrol.apiserver.k8s.io/v1beta2 APIService（v1.29 移除），升级前确认无依赖")
			} else {
				add("弃用 API", "pass", "无目标版本移除的 APIService 存量")
			}
		}
	}

	// 5. etcd 健康（直连各 master 2381 metrics，检查 has_leader）
	etcdOK, etcdTotal := 0, 0
	for _, ep := range []string{"129", "131", "132"} {
		etcdTotal++
		resp, err := httpGetBody("http://192.0.2." + ep + ":2381/metrics")
		if err == nil && strings.Contains(resp, "etcd_server_has_leader 1") {
			etcdOK++
		}
	}
	if etcdOK == etcdTotal {
		add("etcd 健康", "pass", fmt.Sprintf("%d/%d 成员 healthy", etcdOK, etcdTotal))
	} else {
		add("etcd 健康", "fail", fmt.Sprintf("仅 %d/%d 成员 healthy，控制面升级会被阻塞", etcdOK, etcdTotal))
	}

	// 6. master01 磁盘（升级需要下载镜像与二进制，≥80% 禁止）
	if out, err := sshNode("192.0.2.10", "df -h / | awk 'NR==2{print int($5)}'"); err == nil {
		// 输出形如 "82"，解析成整数再比较，避免字符串比较陷阱
		if p, e2 := strconv.Atoi(strings.TrimSpace(out)); e2 == nil {
			if p < 80 {
				add("磁盘水位(master01)", "pass", fmt.Sprintf("使用率 %d%%", p))
			} else {
				add("磁盘水位(master01)", "fail", fmt.Sprintf("使用率 %d%% ≥80%%，先清理（见 SRE 优化文档 sre_clean_disk.sh）", p))
			}
		}
	}

	// 7. 证书有效期
	if out, err := sshNode("192.0.2.10", "kubeadm certs check-expiration 2>/dev/null"); err == nil {
		if strings.Contains(out, "WARNING") || strings.Contains(out, "FAILED") {
			add("证书有效期", "warn", "存在即将过期/异常证书，先 kubeadm certs renew all")
		} else {
			add("证书有效期", "pass", "证书有效期充足")
		}
	}

	// 汇总
	failCount, warnCount := 0, 0
	for _, it := range items {
		if it.Result == "fail" {
			failCount++
		} else if it.Result == "warn" {
			warnCount++
		}
	}
	verdict := "可以升级"
	if failCount > 0 {
		verdict = "禁止升级（存在 FAIL 项）"
	} else if warnCount > 0 {
		verdict = "处理 WARN 项后可升级"
	}
	c.JSON(http.StatusOK, gin.H{
		"currentVersion": ver, "items": items,
		"summary": gin.H{"pass": len(items) - failCount - warnCount, "warn": warnCount, "fail": failCount, "verdict": verdict},
	})
}

// upgradeExport 导出完整升级方案 Markdown（评估结果 + 版本差异 + 步骤 + 回滚 + 脚本）
func upgradeExport(c *gin.Context) {
	target := c.Query("target")
	if target == "" {
		target = "v1.28"
	}
	var b strings.Builder
	b.WriteString("# K8s 集群升级方案（" + target + "）\n\n")
	b.WriteString("> 生成时间: " + time.Now().Format("2006-01-02 15:04:05") +
		" ｜ 生成来源: K8s 管理平台升级助手 ｜ 升级命令请人工执行，平台不自动升级\n\n")

	b.WriteString("## 一、升级前评估\n\n| 检查项 | 结果 | 说明 |\n|---|---|---|\n")
	// 重新跑一遍评估逻辑（内联简化，避免再发一次 HTTP）
	ver := "unknown"
	if cl, err := getClients(); err == nil {
		if sv, e := cl.Discovery.ServerVersion(); e == nil {
			ver = sv.GitVersion
		}
	}
	b.WriteString("| 当前版本 | pass | " + ver + " |\n")
	if out, err := sshNode("192.0.2.10", "df -h / | awk 'NR==2{print int($5)}'"); err == nil {
		b.WriteString("| master01 磁盘 | info | 使用率 " + strings.TrimSpace(out) + "% |\n")
	}
	if out, err := sshNode("192.0.2.10", "kubeadm certs check-expiration 2>/dev/null | tail -3"); err == nil {
		b.WriteString("| 证书 | info | `" + strings.TrimSpace(out) + "` |\n")
	}
	b.WriteString("\n> 完整实时评估请调用 GET /api/upgrade/assessment 或在页面上点「实时评估」。\n\n")

	b.WriteString("## 二、目标版本配置变化\n\n")
	for _, t := range upgradeTargets {
		b.WriteString("### " + t.Version + "（仅可从 " + t.From + " 升级）\n\n")
		b.WriteString("- etcd 要求: " + t.Etcd + "\n- 运行时要求: " + t.Runtime + "\n")
		for _, ch := range t.ApiChanges {
			b.WriteString("- API/配置: " + ch + "\n")
		}
		for _, n := range t.Notes {
			b.WriteString("- 注意: " + n + "\n")
		}
		b.WriteString("\n")
	}

	b.WriteString("## 三、升级步骤\n\n")
	for _, s := range upgradeSteps {
		b.WriteString("### " + s.Title + "\n\n```bash\n" + s.Detail + "\n```\n\n")
	}

	b.WriteString("## 四、回滚方案（kubeadm 不支持降级，靠备份恢复）\n\n")
	for _, s := range rollbackSteps {
		b.WriteString("### " + s.Title + "\n\n```bash\n" + s.Detail + "\n```\n\n")
	}

	b.WriteString("## 五、内置运维脚本\n\n")
	for _, s := range builtinScripts {
		b.WriteString("### " + s["name"] + " —— " + s["desc"] + "\n\n```bash\n" + s["content"] + "\n```\n\n")
	}

	c.Header("Content-Disposition", "attachment; filename=upgrade-plan-"+target+".md")
	c.Data(http.StatusOK, "text/markdown; charset=utf-8", []byte(b.String()))
}

// backupRun 执行组件备份。scope: etcd / certs / all
// 通过 SSH 在 master01 上执行对应备份脚本；脚本必须已上传到 /root/cluster-ops/
func backupRun(c *gin.Context) {
	var req struct {
		Scope string `json:"scope"` // etcd / certs / all
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Scope == "" {
		req.Scope = "all"
	}
	results := []map[string]string{}
	run := func(name, script, ip string) {
		// 先确认脚本存在，不存在给清晰提示（否则 SSH 输出为空难以定位）
		if probe, _ := sshNode(ip, "test -f "+script+" && echo exist"); !strings.Contains(probe, "exist") {
			results = append(results, map[string]string{
				"name": name, "status": "error",
				"output": "备份脚本不存在: " + script + "（请先把 cluster-upgrade/scripts/ 下的脚本上传到服务器）",
			})
			return
		}
		out, execErr := sshNode(ip, "bash "+script)
		status, msg := "success", "完成"
		if execErr != nil {
			// 脚本 set -e 失败会非 0 退出；把输出带给前端便于定位
			status, msg = "error", strings.TrimSpace(out)
			if msg == "" {
				msg = execErr.Error()
			}
		}
		results = append(results, map[string]string{"name": name, "status": status, "output": msg})
	}
	if req.Scope == "etcd" || req.Scope == "all" {
		run("etcd 快照", "/root/cluster-ops/backup_etcd.sh", "192.0.2.10")
	}
	if req.Scope == "certs" || req.Scope == "all" {
		run("证书/配置打包", "/root/cluster-ops/backup_certs_config.sh", "192.0.2.10")
	}
	// 备份完成后按保留策略自动清理旧备份
	cleanupInfo := gin.H{}
	if policy := loadRetention(); policy.AutoClean {
		deleted, failed, freed := runCleanup(policy)
		cleanupInfo = gin.H{
			"autoCleaned": true, "deleted": deleted, "failed": failed,
			"freedBytes": freed, "freedSize": humanSize(freed),
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "results": results, "cleanup": cleanupInfo})
}

// backupList 列出 /opt/cluster-backups/ 下的备份文件（名称/大小/时间）
// 实现说明：
//   旧实现用 `ls -lh` 的输出按位置取字段（f[len-5] 当大小），但 ls 的列数会随
//   时间格式、权限位、链接数变化，导致「大小」列取到的是属主（root）。这里改为
//   直接读目录项（os.ReadDir）取真实的字节数，时间用文件 mtime，不再解析文本。
//   平台部署在 master01 上，备份目录也在本机，读不到时再回退到 SSH。
func backupList(c *gin.Context) {
	r := loadRetention()
	items := listBackupFiles()
	items, total, expired := applyRetention(items, r)
	c.JSON(http.StatusOK, gin.H{
		"items": items, "total": len(items),
		"totalBytes": total, "totalSize": humanSize(total),
		"expiredCount": len(expired), "policy": r,
	})
}

// backupFile 一条备份文件记录
type backupFile struct {
	File  string `json:"file"`   // 文件名
	Bytes int64  `json:"bytes"`  // 精确字节数
	Size  string `json:"size"`   // 人类可读大小，如 1.2 MB
	Time  string `json:"time"`   // 修改时间
	Dir   string `json:"dir"`    // 所属子目录（etcd / config）
	TS    int64  `json:"ts"`     // 修改时间戳（用于排序）
	Keep  bool   `json:"keep"`   // 按当前保留策略是否保留
	Age   int    `json:"age"`    // 距今天数
}

// backupRetention 备份保留策略
// 保留判定：一份备份只要「在保留份数之内」或「在保留天数之内」任一满足就保留；
// 只有两条都不满足才清理。某个维度填 0 表示该维度不限制，两个都填 0 表示不清理。
type backupRetention struct {
	KeepCount int  `json:"keepCount"` // 保留最近 N 份，0 = 不按份数限制
	KeepDays  int  `json:"keepDays"`  // 保留最近 N 天，0 = 不按天数限制
	AutoClean bool `json:"autoClean"` // 执行备份后是否自动清理
}

// 默认策略：保留最近 5 份、30 天，执行备份后自动清理
var defaultRetention = backupRetention{KeepCount: 5, KeepDays: 30, AutoClean: true}

// retentionPaths 策略文件候选路径（按优先级；release 目录会被切换，故不放在其中）
var retentionPaths = []string{
	"/opt/k8s-manager/retention.json",
	"./retention.json",
}

// retentionFilePath 返回当前可用的策略文件路径（优先已有文件的，其次第一个可写目录）
func retentionFilePath() string {
	for _, p := range retentionPaths {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	for _, p := range retentionPaths {
		dir := filepath.Dir(p)
		if dir == "." {
			return p
		}
		if err := os.MkdirAll(dir, 0755); err == nil {
			return p
		}
	}
	return ""
}

// loadRetention 读取保留策略（读不到则用默认值）
// 注意：策略文件里的值全部生效，包括 0（0 = 该维度不限制），
// 不能拿 0 去套默认值，否则「保留 0 份 / 0 天」会被悄悄改回默认策略。
func loadRetention() backupRetention {
	r := defaultRetention
	p := retentionFilePath()
	if p == "" {
		return r
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return r
	}
	var saved backupRetention
	if err := json.Unmarshal(data, &saved); err != nil {
		return r
	}
	return saved
}

// saveRetention 保存保留策略
func saveRetention(r backupRetention) error {
	if r.KeepCount < 0 || r.KeepDays < 0 {
		return fmt.Errorf("保留份数/天数不能为负数")
	}
	p := retentionFilePath()
	if p == "" {
		return fmt.Errorf("没有可写的策略文件路径")
	}
	data, _ := json.MarshalIndent(r, "", "  ")
	return os.WriteFile(p, data, 0644)
}

// applyRetention 给备份列表打上「保留 / 将清理」标记，并统计占用空间
// 判定规则：一份备份只要满足「在保留份数之内」或「在保留天数之内」任意一条就保留；
// 只有两条都不满足（即超出份数且超过天数）才会被清理。
// 某个维度填 0 表示该维度不限制（不保护任何文件，也不阻止清理）。
// 两个维度都为 0 时视为「不清理」。
func applyRetention(items []backupFile, r backupRetention) ([]backupFile, int64, []backupFile) {
	now := time.Now()
	total := int64(0)
	for i := range items {
		items[i].Age = int(now.Sub(time.Unix(items[i].TS, 0)).Hours() / 24)
		total += items[i].Bytes
	}
	noLimit := r.KeepCount == 0 && r.KeepDays == 0
	// items 已按时间倒序：超出份数的是靠后的那些
	for i := range items {
		withinCount := r.KeepCount > 0 && i < r.KeepCount
		withinDays := r.KeepDays > 0 && items[i].Age <= r.KeepDays
		items[i].Keep = noLimit || withinCount || withinDays
	}
	keep := []backupFile{}
	expired := []backupFile{}
	for _, it := range items {
		if it.Keep {
			keep = append(keep, it)
		} else {
			expired = append(expired, it)
		}
	}
	return items, total, expired
}

// backupRetentionHandler GET/POST /api/backup/retention
// GET  返回当前策略 + 列表统计；POST 保存策略
func backupRetentionHandler(c *gin.Context) {
	if c.Request.Method == http.MethodPost {
		var req backupRetention
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误: " + err.Error()})
			return
		}
		if err := saveRetention(req); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}
	r := loadRetention()
	items := listBackupFiles()
	items, total, expired := applyRetention(items, r)
	c.JSON(http.StatusOK, gin.H{
		"policy":     r,
		"items":      items,
		"totalCount": len(items),
		"totalBytes": total,
		"totalSize":  humanSize(total),
		"expired":    expired,
		"keepCount":  len(items) - len(expired),
	})
}

// runCleanup 按策略删除过期备份，返回已删除文件名、失败项与释放字节数
func runCleanup(r backupRetention) ([]string, []map[string]string, int64) {
	items := listBackupFiles()
	_, _, expired := applyRetention(items, r)
	deleted := []string{}
	failed := []map[string]string{}
	freed := int64(0)
	for _, it := range expired {
		if err := os.Remove(backupFilePath(it)); err != nil {
			failed = append(failed, map[string]string{"file": it.File, "reason": err.Error()})
			continue
		}
		deleted = append(deleted, it.File)
		freed += it.Bytes
	}
	return deleted, failed, freed
}

// backupCleanupHandler POST /api/backup/cleanup
// body: {dryRun: true} 只预览不删除
func backupCleanupHandler(c *gin.Context) {
	var req struct {
		DryRun bool `json:"dryRun"`
	}
	c.ShouldBindJSON(&req) // 可选参数，解析失败不阻断

	r := loadRetention()
	items := listBackupFiles()
	items, total, expired := applyRetention(items, r)
	if len(expired) == 0 {
		c.JSON(http.StatusOK, gin.H{
			"deleted": []string{}, "failed": []map[string]string{},
			"freedBytes": 0, "freedSize": humanSize(0),
			"message": "当前策略下没有需要清理的备份", "totalBytes": total,
		})
		return
	}
	if req.DryRun {
		c.JSON(http.StatusOK, gin.H{
			"dryRun": true, "deleted": expired, "totalBytes": total,
			"message": fmt.Sprintf("将清理 %d 份备份，释放 %s", len(expired), humanSize(sumBytes(expired))),
		})
		return
	}

	deleted, failed, freed := runCleanup(r)
	c.JSON(http.StatusOK, gin.H{
		"deleted": deleted, "failed": failed,
		"freedBytes": freed, "freedSize": humanSize(freed),
		"totalBytes": total,
		"message": fmt.Sprintf("已清理 %d 份备份，释放 %s", len(deleted), humanSize(freed)),
	})
}

// sumBytes 累加字节数
func sumBytes(items []backupFile) int64 {
	var t int64
	for _, it := range items {
		t += it.Bytes
	}
	return t
}

// backupFilePath 备份文件完整路径
func backupFilePath(it backupFile) string {
	return "/opt/cluster-backups/" + it.Dir + "/" + it.File
}

// listBackupFiles 读取备份文件列表（本地优先，失败回退 SSH）
func listBackupFiles() []backupFile {
	items := []backupFile{}
	dirs := map[string]string{
		"/opt/cluster-backups/etcd":   "etcd",
		"/opt/cluster-backups/config": "config",
	}
	for dir, label := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			items = append(items, backupFile{
				File:  e.Name(),
				Bytes: info.Size(),
				Size:  humanSize(info.Size()),
				Time:  info.ModTime().Format("2006-01-02 15:04"),
				Dir:   label,
				TS:    info.ModTime().Unix(),
			})
		}
	}
	if len(items) == 0 {
		// 本机没有备份目录（例如平台部署在别的机器上）→ 回退到 master01
		items = listBackupFilesViaSSH()
	}
	// 新的在前；同一分钟内按文件名兜底排序
	sort.Slice(items, func(i, j int) bool {
		if items[i].TS != items[j].TS {
			return items[i].TS > items[j].TS
		}
		return items[i].File > items[j].File
	})
	return items
}

// listBackupFilesViaSSH 通过 find -printf 取明确字段（文件名/字节数/时间），避免解析 ls 列
func listBackupFilesViaSSH() []backupFile {
	out, err := sshNode("192.0.2.10",
		"find /opt/cluster-backups/etcd /opt/cluster-backups/config -maxdepth 1 -type f -printf '%f\\t%s\\t%TY-%Tm-%Td %TH:%TM\\t%h\\n' 2>/dev/null")
	if err != nil && strings.TrimSpace(out) == "" {
		return []backupFile{}
	}
	items := []backupFile{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(strings.TrimSpace(line), "\t")
		if len(f) < 3 {
			continue
		}
		bytes, _ := strconv.ParseInt(f[1], 10, 64)
		item := backupFile{File: f[0], Bytes: bytes, Size: humanSize(bytes), Time: f[2]}
		if len(f) > 3 {
			item.Dir = strings.TrimPrefix(f[3], "/opt/cluster-backups/")
		}
		if t, e := time.ParseInLocation("2006-01-02 15:04", item.Time, time.Local); e == nil {
			item.TS = t.Unix()
		}
		items = append(items, item)
	}
	return items
}

// humanSize 把字节数转成人类可读大小
func humanSize(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit && exp < 3; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGT"[exp])
}

// httpGetBody 简易 GET 工具（etcd 2381 metrics 用；单独写避免依赖全局 client 配置）
func httpGetBody(url string) (string, error) {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	buf := make([]byte, 0, 8192)
	tmp := make([]byte, 4096)
	for {
		n, e := resp.Body.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if e != nil {
			break
		}
	}
	return string(buf), nil
}
