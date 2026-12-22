package main

import (
	"bufio"
	"fmt"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

// =============================================================================
// etcd 存储监控
//   直接抓取各 master 的 etcd metrics 端口 2381（HTTP 明文，无需证书），
//   解析出配额(quota)、实际占用(db size)、key 数、leader 状态。
//   注意：本集群 Prometheus 的 NodePort 30031 当前不通，因此不依赖 Prometheus，
//   改直连 2381，保证监控数据在管理平台始终可用。
// =============================================================================

// etcdEndpoints 从环境变量取，逗号分隔；默认三个 master 的 metrics 地址
var etcdEndpoints = func() []string {
	raw := envOr("ETCD_METRICS_ENDPOINTS",
		"http://192.0.2.10:2381,http://192.0.2.12:2381,http://192.0.2.13:2381")
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}()

// etcdMetricLine 从 metrics 文本里按指标名取数值（支持 2.147483648e+09 科学计数法）
func etcdMetricLine(text, name string) (float64, bool) {
	scanner := bufio.NewScanner(strings.NewReader(text))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// 指标行格式：metric_name value
		if strings.HasPrefix(line, name+" ") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				if v, err := strconv.ParseFloat(fields[1], 64); err == nil {
					return v, true
				}
			}
		}
	}
	return 0, false
}

// etcdLevel 按使用率判健康等级：>=90% critical，>=75% warning，否则 ok
func etcdLevel(pct float64) string {
	if pct >= 90 {
		return "critical"
	}
	if pct >= 75 {
		return "warning"
	}
	return "ok"
}

// etcdStorage 聚合所有 etcd 成员的存储状态
func etcdStorage(c *gin.Context) {
	names := nodeNameMap() // IP -> 节点名，展示更友好
	type member struct {
		Name          string  `json:"name"`
		Endpoint      string  `json:"endpoint"`
		QuotaBytes    int64   `json:"quotaBytes"`
		DbSizeBytes   int64   `json:"dbSizeBytes"`
		UsedPercent   float64 `json:"usedPercent"`
		Keys          int64   `json:"keys"`
		IsLeader      bool    `json:"isLeader"`
		HasLeader     bool    `json:"hasLeader"`
		LeaderChanges int64   `json:"leaderChanges"`
		Level         string  `json:"level"`
		Reachable     bool    `json:"reachable"`
		DefaultQuota  bool    `json:"defaultQuota"` // 是否使用 etcd 默认 2GiB 配额
	}

	members := make([]member, 0, len(etcdEndpoints))
	maxPct := 0.0
	healthy := 0
	leaderName := ""

	for _, ep := range etcdEndpoints {
		m := member{Endpoint: ep, Level: "unreachable"}
		// 从 URL 里取 IP，映射到节点名
		host := strings.TrimPrefix(strings.TrimPrefix(ep, "http://"), "https://")
		host = strings.Split(host, ":")[0]
		if n := names[host]; n != "" {
			m.Name = n
		} else {
			m.Name = host
		}

		resp, err := monitorHTTP.Get(strings.TrimRight(ep, "/") + "/metrics")
		if err != nil {
			members = append(members, m)
			continue
		}
		buf := make([]byte, 0, 64*1024)
		tmp := make([]byte, 8192)
		for {
			n, e := resp.Body.Read(tmp)
			buf = append(buf, tmp[:n]...)
			if e != nil {
				break
			}
			if len(buf) > 2*1024*1024 {
				break
			}
		}
		resp.Body.Close()
		text := string(buf)

		quota, okQ := etcdMetricLine(text, "etcd_server_quota_backend_bytes")
		dbSize, okD := etcdMetricLine(text, "etcd_mvcc_db_total_size_in_bytes")
		if !okQ || !okD {
			members = append(members, m)
			continue
		}

		keys, _ := etcdMetricLine(text, "etcd_debugging_mvcc_keys_total")
		isLeader, _ := etcdMetricLine(text, "etcd_server_is_leader")
		hasLeader, _ := etcdMetricLine(text, "etcd_server_has_leader")
		changes, _ := etcdMetricLine(text, "etcd_server_leader_changes_seen_total")

		m.Reachable = true
		m.QuotaBytes = int64(quota)
		m.DbSizeBytes = int64(dbSize)
		m.Keys = int64(keys)
		m.IsLeader = isLeader == 1
		m.HasLeader = hasLeader == 1
		m.LeaderChanges = int64(changes)
		// 2147483648 = 2GiB，即 etcd 3.5 默认配额
		m.DefaultQuota = m.QuotaBytes == 2147483648
		if quota > 0 {
			m.UsedPercent = float64(dbSize) / quota * 100
		}
		m.Level = etcdLevel(m.UsedPercent)

		if m.UsedPercent > maxPct {
			maxPct = m.UsedPercent
		}
		if m.Level == "ok" {
			healthy++
		}
		if m.IsLeader {
			leaderName = m.Name
		}
		members = append(members, m)
	}

	c.JSON(200, gin.H{
		"ok":             true,
		"members":        members,
		"memberCount":    len(members),
		"healthyCount":   healthy,
		"leader":         leaderName,
		"maxUsedPercent": fmt.Sprintf("%.2f", maxPct),
		"maxLevel":       etcdLevel(maxPct),
		// 集群总配额只算一次（各成员配额相同，避免重复累加误导）
		"quotaBytes": func() int64 {
			for _, m := range members {
				if m.QuotaBytes > 0 {
					return m.QuotaBytes
				}
			}
			return 0
		}(),
		"defaultQuota": func() bool {
			for _, m := range members {
				if m.QuotaBytes > 0 {
					return m.DefaultQuota
				}
			}
			return false
		}(),
	})
}
