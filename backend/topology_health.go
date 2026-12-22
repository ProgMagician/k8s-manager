package main

// topology_health.go —— 资源健康状态评估
// 目标：让拓扑图不只回答「谁连着谁」，还要回答「健康不健康、有没有风险」。
// 状态等级：
//
//	healthy  绿  —— 一切正常
//	warning  黄  —— 可用但有隐患（Pending、重启多、证书临期、无后端端点……）
//	critical 红  —— 已经出故障（CrashLoop/OOM/NotReady/Failed/证书过期……）
//	unknown  灰  —— 无从判断（如无 selector 的 Service）

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	storagev1 "k8s.io/api/storage/v1"
)

const (
	statusHealthy  = "healthy"
	statusWarning  = "warning"
	statusCritical = "critical"
	statusUnknown  = "unknown"
)

// statusRank 严重程度排序，数值越大越严重
func statusRank(s string) int {
	switch s {
	case statusCritical:
		return 3
	case statusWarning:
		return 2
	case statusHealthy:
		return 1
	default:
		return 0
	}
}

// worseStatus 取两者中更严重的等级
func worseStatus(a, b string) string {
	if statusRank(a) >= statusRank(b) {
		return a
	}
	return b
}

// healthInfo 资源健康评估结果
type healthInfo struct {
	Status string   `json:"status"`             // healthy/warning/critical/unknown
	Text   string   `json:"statusText"`         // 中文状态，如「CrashLoopBackOff」
	Reason string   `json:"reason,omitempty"`   // 异常原因
	Badges []string `json:"badges,omitempty"`   // 关键指标标签，如「重启 5 次」
}

// ---------------- 节点 ----------------

// evalNode 评估节点健康：Ready / 内存压力 / 磁盘压力 / 进程压力 / 是否被 cordon
func evalNode(n *corev1.Node) healthInfo {
	info := healthInfo{Status: statusHealthy, Text: "Ready"}
	ready := false
	for _, c := range n.Status.Conditions {
		switch c.Type {
		case corev1.NodeReady:
			if c.Status == corev1.ConditionTrue {
				ready = true
			} else {
				info.Status = statusCritical
				info.Text = "NotReady"
				info.Reason = trimEventText(c.Reason + " " + c.Message)
			}
		case corev1.NodeMemoryPressure:
			if c.Status == corev1.ConditionTrue {
				info.Status = worseStatus(info.Status, statusWarning)
				info.Text = "内存压力"
				info.Reason = "MemoryPressure=True，节点内存不足，Pod 可能被驱逐"
				info.Badges = append(info.Badges, "内存压力")
			}
		case corev1.NodeDiskPressure:
			if c.Status == corev1.ConditionTrue {
				info.Status = worseStatus(info.Status, statusWarning)
				info.Text = "磁盘压力"
				info.Reason = "DiskPressure=True，节点磁盘空间不足"
				info.Badges = append(info.Badges, "磁盘压力")
			}
		case corev1.NodePIDPressure:
			if c.Status == corev1.ConditionTrue {
				info.Status = worseStatus(info.Status, statusWarning)
				info.Text = "进程数压力"
				info.Reason = "PIDPressure=True，节点进程数接近上限"
				info.Badges = append(info.Badges, "进程压力")
			}
		case corev1.NodeNetworkUnavailable:
			if c.Status == corev1.ConditionTrue {
				info.Status = worseStatus(info.Status, statusWarning)
				info.Badges = append(info.Badges, "网络不可用")
			}
		}
	}
	if !ready && info.Status == statusHealthy {
		info.Status = statusCritical
		info.Text = "NotReady"
	}
	if n.Spec.Unschedulable {
		info.Status = worseStatus(info.Status, statusWarning)
		info.Badges = append(info.Badges, "已 cordon")
		if info.Reason == "" {
			info.Reason = "节点已 cordon，新 Pod 不会再调度到该节点"
		}
	}
	return info
}

// ---------------- Pod ----------------

// evalPod 评估 Pod 健康：容器等待原因 / OOM / 重启次数 / 是否可调度
func evalPod(p *corev1.Pod) (healthInfo, int) {
	info := healthInfo{Status: statusHealthy}
	restarts := 0

	for _, cs := range p.Status.ContainerStatuses {
		restarts += int(cs.RestartCount)
		if w := cs.State.Waiting; w != nil {
			switch w.Reason {
			case "CrashLoopBackOff":
				info.Status = statusCritical
				info.Text = "CrashLoopBackOff"
				info.Reason = trimEventText(w.Message)
			case "ImagePullBackOff", "ErrImagePull", "InvalidImageName", "ErrImageNeverPull", "RegistryUnavailable":
				info.Status = statusCritical
				info.Text = w.Reason
				info.Reason = trimEventText(w.Message)
			case "CreateContainerConfigError", "CreateContainerError", "InvalidConfig", "RunContainerError":
				info.Status = statusCritical
				info.Text = w.Reason
				info.Reason = trimEventText(w.Message)
			default:
				info.Status = worseStatus(info.Status, statusWarning)
				if info.Status == statusWarning {
					info.Text = w.Reason
					info.Reason = trimEventText(w.Message)
				}
			}
			info.Badges = append(info.Badges, cs.Name+":"+w.Reason)
		}
		if t := cs.LastTerminationState.Terminated; t != nil {
			if t.ExitCode == 137 || t.Reason == "OOMKilled" {
				info.Status = worseStatus(info.Status, statusCritical)
				info.Text = "OOMKilled"
				info.Reason = "容器 " + cs.Name + " 之前被 OOMKilled (exit 137)"
				info.Badges = append(info.Badges, "OOMKilled")
			}
		}
	}

	scheduled, ready := false, false
	for _, c := range p.Status.Conditions {
		switch c.Type {
		case corev1.PodScheduled:
			if c.Status == corev1.ConditionTrue {
				scheduled = true
			} else {
				info.Status = worseStatus(info.Status, statusCritical)
				info.Text = "无法调度"
				info.Reason = trimEventText(c.Message)
			}
		case corev1.ContainersReady:
			if c.Status == corev1.ConditionTrue {
				ready = true
			}
		}
	}

	switch p.Status.Phase {
	case corev1.PodRunning:
		if !ready && info.Status == statusHealthy {
			info.Status = statusWarning
			info.Text = "容器未就绪"
		}
		if restarts >= 3 && info.Status == statusHealthy {
			info.Status = statusWarning
			info.Text = "重启频繁"
			info.Reason = fmt.Sprintf("容器累计重启 %d 次", restarts)
		}
	case corev1.PodPending:
		info.Status = worseStatus(info.Status, statusWarning)
		if info.Text == "" {
			info.Text = "Pending"
		}
		if !scheduled {
			info.Status = statusCritical
			info.Text = "无法调度"
		}
	case corev1.PodFailed:
		info.Status = statusCritical
		info.Text = "Failed"
		info.Reason = "Pod 已失败，请查看事件与日志"
	case corev1.PodSucceeded:
		info.Status = statusHealthy
		info.Text = "Completed"
	case corev1.PodUnknown:
		info.Status = statusCritical
		info.Text = "Unknown"
	}
	if restarts > 0 {
		info.Badges = append(info.Badges, fmt.Sprintf("重启 %d 次", restarts))
	}
	if info.Status == statusHealthy && info.Text == "" {
		info.Text = string(p.Status.Phase)
	}
	return info, restarts
}

// ---------------- 工作负载 ----------------

// evalReplicas 评估工作负载副本健康度
func evalReplicas(desired, ready, available, updated int32) healthInfo {
	info := healthInfo{Status: statusHealthy}
	switch {
	case desired == 0:
		info.Status = statusWarning
		info.Text = "副本数为 0"
		info.Reason = "期望副本为 0，服务未实际运行"
	case ready == desired:
		info.Text = fmt.Sprintf("运行中 %d/%d", ready, desired)
		if available < desired {
			info.Status = statusWarning
			info.Reason = fmt.Sprintf("就绪 %d 但可用 %d，可能正在滚动更新", ready, available)
		}
	case ready == 0:
		info.Status = statusCritical
		info.Text = "全部不可用"
		info.Reason = fmt.Sprintf("期望 %d 个副本，就绪 0 个", desired)
	default:
		info.Status = statusWarning
		info.Text = fmt.Sprintf("部分就绪 %d/%d", ready, desired)
		info.Reason = fmt.Sprintf("期望 %d 个副本，仅 %d 个就绪", desired, ready)
	}
	if updated > 0 && updated < desired {
		info.Badges = append(info.Badges, fmt.Sprintf("更新中 %d/%d", updated, desired))
	}
	return info
}

// ---------------- Service ----------------

// evalService 评估 Service：是否有可用的后端端点
func evalService(svc *corev1.Service, endpoints int) healthInfo {
	info := healthInfo{Status: statusHealthy}
	if svc.Spec.Type == corev1.ServiceTypeExternalName {
		info.Text = "ExternalName"
		info.Badges = append(info.Badges, "外部域名")
		return info
	}
	if len(svc.Spec.Selector) == 0 {
		info.Status = statusWarning
		info.Text = "无 selector"
		info.Reason = "未配置 selector，需手工维护 Endpoints，服务不会自动关联 Pod"
		return info
	}
	switch {
	case endpoints == 0:
		info.Status = statusCritical
		info.Text = "无后端端点"
		info.Reason = "没有任何 Pod 命中该 Service 的 selector，访问将直接失败"
	default:
		info.Text = fmt.Sprintf("%d 个后端端点", endpoints)
	}
	return info
}

// ---------------- Ingress ----------------

// evalIngress 评估 Ingress：路由规则 / IngressClass / TLS 证书
func evalIngress(ing *networkingv1.Ingress, tlsMissing []string, certExpiring []string) healthInfo {
	info := healthInfo{Status: statusHealthy}
	if len(ing.Spec.Rules) == 0 && ing.Spec.DefaultBackend == nil {
		info.Status = statusWarning
		info.Text = "无路由规则"
		info.Reason = "未配置 rules 与 defaultBackend，该 Ingress 不会转发任何流量"
	}
	if ing.Spec.IngressClassName == nil || *ing.Spec.IngressClassName == "" {
		info.Status = worseStatus(info.Status, statusWarning)
		info.Badges = append(info.Badges, "未指定 IngressClass")
	}
	if len(tlsMissing) > 0 {
		info.Status = worseStatus(info.Status, statusCritical)
		info.Text = "TLS Secret 缺失"
		info.Reason = "引用的证书 Secret 不存在："
		info.Reason += strings.Join(tlsMissing, ", ")
	}
	if len(certExpiring) > 0 {
		info.Status = worseStatus(info.Status, statusWarning)
		info.Text = "证书临期"
		info.Reason = "以下证书将在 30 天内过期：" + strings.Join(certExpiring, ", ")
		info.Badges = append(info.Badges, "证书临期")
	}
	if info.Status == statusHealthy {
		info.Text = "路由正常"
	}
	return info
}

// ---------------- 存储 ----------------

// evalPVC 评估 PVC
func evalPVC(phase string) healthInfo {
	switch phase {
	case string(corev1.ClaimBound):
		return healthInfo{Status: statusHealthy, Text: "Bound"}
	case string(corev1.ClaimPending):
		return healthInfo{Status: statusWarning, Text: "Pending", Reason: "尚未绑定到 PV，可能是 StorageClass 供应器未就绪或容量不足"}
	case string(corev1.ClaimLost):
		return healthInfo{Status: statusCritical, Text: "Lost", Reason: "绑定的 PV 丢失，存储不可用"}
	default:
		return healthInfo{Status: statusUnknown, Text: phase}
	}
}

// evalStorageClass 评估 StorageClass
func evalStorageClass(sc *storagev1.StorageClass) healthInfo {
	info := healthInfo{Status: statusHealthy, Text: "可用"}
	if sc.Annotations["storageclass.kubernetes.io/is-default-class"] == "true" {
		info.Badges = append(info.Badges, "默认类")
	}
	if sc.ReclaimPolicy != nil && *sc.ReclaimPolicy == corev1.PersistentVolumeReclaimDelete {
		info.Status = statusWarning
		info.Text = "回收策略 Delete"
		info.Reason = "PV 删除时数据一并删除，数据类卷建议使用 Retain"
	}
	return info
}

// ---------------- 证书 ----------------

// certExpiry 解析 TLS 证书，返回到期时间
func certExpiry(certPEM []byte) (time.Time, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return time.Time{}, fmt.Errorf("证书 PEM 解析失败")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return time.Time{}, err
	}
	return cert.NotAfter, nil
}

// evalCert 评估 TLS 证书有效期
func evalCert(certPEM []byte) healthInfo {
	info := healthInfo{Status: statusHealthy, Text: "有效"}
	exp, err := certExpiry(certPEM)
	if err != nil {
		return healthInfo{Status: statusUnknown, Text: "无法解析"}
	}
	days := int(time.Until(exp).Hours() / 24)
	if days < 0 {
		return healthInfo{Status: statusCritical, Text: "已过期", Reason: fmt.Sprintf("证书已于 %s 过期", exp.Format("2006-01-02"))}
	}
	info.Badges = append(info.Badges, fmt.Sprintf("%d 天后到期", days))
	if days <= 30 {
		info.Status = statusWarning
		info.Text = "即将过期"
		info.Reason = fmt.Sprintf("证书将于 %s 过期（剩余 %d 天）", exp.Format("2006-01-02"), days)
	}
	return info
}

// ---------------- 工具 ----------------

// trimEventText 压缩事件/原因文本，控制在 160 字以内
func trimEventText(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if len(s) > 160 {
		return s[:160] + "…"
	}
	return s
}

// durationText 把时长格式化成人类可读文本
func durationText(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d 秒", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d 分 %d 秒", int(d.Minutes()), int(d.Seconds())%60)
	case d < 24*time.Hour:
		return fmt.Sprintf("%d 小时 %d 分", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%d 天 %d 小时", int(d.Hours())/24, int(d.Hours())%24)
	}
}
