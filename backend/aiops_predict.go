package main

// aiops_predict.go —— AIOps 容量预测
// 用 Prometheus 区间查询拉历史曲线，做最小二乘线性回归，预测未来 7 天走势，
// 并给出「预计什么时候磁盘/内存会打满」以及处置建议（事前预判，而不是炸了再救）。

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

// promPoint 曲线上的一个点
type promPoint struct {
	TS  float64 // unix 时间（秒）
	Val float64
}

// promSeries 一条时间序列
type promSeries struct {
	Metric map[string]string
	Values []promPoint
}

// promRangeQuery 执行区间查询
func promRangeQuery(expr string, start, end time.Time, step time.Duration) ([]promSeries, error) {
	params := url.Values{}
	params.Set("query", expr)
	params.Set("start", strconv.FormatInt(start.Unix(), 10))
	params.Set("end", strconv.FormatInt(end.Unix(), 10))
	params.Set("step", strconv.FormatInt(int64(step.Seconds()), 10))
	var pm struct {
		Status string `json:"status"`
		Data   struct {
			ResultType string `json:"resultType"`
			Result     []struct {
				Metric map[string]string `json:"metric"`
				Values [][]interface{}   `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := doProm("/api/v1/query_range", params, &pm); err != nil {
		return nil, err
	}
	out := []promSeries{}
	for _, r := range pm.Data.Result {
		s := promSeries{Metric: r.Metric}
		for _, v := range r.Values {
			if len(v) < 2 {
				continue
			}
			ts, err1 := strconv.ParseFloat(fmt.Sprint(v[0]), 64)
			val, err2 := strconv.ParseFloat(fmt.Sprint(v[1]), 64)
			if err1 != nil || err2 != nil {
				continue
			}
			s.Values = append(s.Values, promPoint{TS: ts, Val: val})
		}
		if len(s.Values) > 0 {
			out = append(out, s)
		}
	}
	return out, nil
}

// regression 对序列做最小二乘线性回归，返回 (斜率/小时, 截距, 相关系数R²)
func regression(pts []promPoint) (slope, intercept, r2 float64) {
	n := float64(len(pts))
	if n < 3 {
		return 0, 0, 0
	}
	var sx, sy, sxy, sxx, syy float64
	for _, p := range pts {
		x := p.TS / 3600 // 以小时为自变量
		y := p.Val
		sx += x
		sy += y
		sxy += x * y
		sxx += x * x
		syy += y * y
	}
	den := n*sxx - sx*sx
	if den == 0 {
		return 0, 0, 0
	}
	slope = (n*sxy - sx*sy) / den
	intercept = (sy - slope*sx) / n
	// R²
	ssTot := syy - (sy*sy)/n
	ssRes := 0.0
	for _, p := range pts {
		x := p.TS / 3600
		yhat := slope*x + intercept
		ssRes += (p.Val - yhat) * (p.Val - yhat)
	}
	if ssTot > 0 {
		r2 = 1 - ssRes/ssTot
	}
	return slope, intercept, r2
}

// forecastItem 一条预测结果
type forecastItem struct {
	Target     string  `json:"target"`     // 节点名
	Metric     string  `json:"metric"`     // 磁盘使用率 / 内存使用率 / CPU 使用率
	Current    float64 `json:"current"`    // 当前值 %
	Avg        float64 `json:"avg"`        // 周期均值 %
	Max        float64 `json:"max"`        // 周期峰值 %
	Slope      float64 `json:"slope"`      // 每小时变化（%/h）
	Forecast7d float64 `json:"forecast7d"` // 7 天后预测值 %
	R2         float64 `json:"r2"`         // 拟合优度
	ExhaustIn  string  `json:"exhaustIn,omitempty"`
	Risk       string  `json:"risk"` // high | medium | low | stable
	Advice     string  `json:"advice"`
}

// aiopsForecastHandler GET /api/aiops/forecast?days=7
func aiopsForecastHandler(c *gin.Context) {
	days, _ := strconv.Atoi(c.DefaultQuery("days", "7"))
	if days < 1 || days > 30 {
		days = 7
	}
	end := time.Now()
	start := end.Add(-7 * 24 * time.Hour)
	step := time.Hour

	queries := []struct {
		key    string
		label  string
		expr   string
		advice string
	}{
		{
			key: "disk", label: "磁盘使用率",
			expr:   `100 - 100 * node_filesystem_avail_bytes{mountpoint="/",fstype!~"tmpfs|overlay"} / node_filesystem_size_bytes{mountpoint="/",fstype!~"tmpfs|overlay"}`,
			advice: "清理容器日志（journalctl --vacuum-size）、无用镜像与历史快照；必要时扩容云盘或迁移数据目录",
		},
		{
			key: "memory", label: "内存使用率",
			expr:   `100 * (1 - node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes)`,
			advice: "排查内存泄漏与缓存占用，必要时调大 Pod 的 memory limit 或把热点负载迁走",
		},
		{
			key: "cpu", label: "CPU 使用率",
			expr:   `100 - 100 * avg(rate(node_cpu_seconds_total{mode="idle"}[5m])) by (instance)`,
			advice: "确认是否有异常进程或流量突增；长期高水位应考虑扩容节点或迁移负载",
		},
	}

	items := []forecastItem{}
	ipToNode := nodeNameMap() // 把 instance 的 IP 翻译成节点名，展示更友好
	for _, q := range queries {
		series, err := promRangeQuery(q.expr, start, end, step)
		if err != nil {
			continue
		}
		for _, s := range series {
			target := s.Metric["nodename"]
			if target == "" {
				target = s.Metric["instance"]
			}
			if target == "" {
				continue
			}
			// 去掉端口后缀
			if i := lastIndexByte(target, ':'); i > 0 {
				target = target[:i]
			}
			if name, ok := ipToNode[target]; ok && name != "" {
				target = name
			}
			slope, intercept, r2 := regression(s.Values)
			last := s.Values[len(s.Values)-1]
			current := last.Val
			avg, max := 0.0, 0.0
			for _, p := range s.Values {
				avg += p.Val
				if p.Val > max {
					max = p.Val
				}
			}
			avg /= float64(len(s.Values))
			hoursAhead := float64(days * 24)
			fc := slope*(last.TS/3600+hoursAhead) + intercept
			item := forecastItem{
				Target: target, Metric: q.label, Current: round1(current), Avg: round1(avg),
				Max: round1(max), Slope: round2(slope), Forecast7d: round1(fc), R2: round2(r2),
				Advice: q.advice,
			}
			// 预计打满时间
			if slope > 0 && current < 100 {
				need := (100 - current) / slope
				if need > 0 && need < 24*90 {
					item.ExhaustIn = fmt.Sprintf("约 %d 天后达到 100%%", int(math.Ceil(need/24)))
				}
			}
			item.Risk = forecastRisk(item)
			items = append(items, item)
		}
	}
	// 风险高的排前面
	sort.SliceStable(items, func(i, j int) bool {
		ri, rj := riskRank(items[i].Risk), riskRank(items[j].Risk)
		if ri != rj {
			return ri > rj
		}
		return items[i].Forecast7d > items[j].Forecast7d
	})
	c.JSON(http.StatusOK, gin.H{
		"items": items, "total": len(items), "days": days,
		"window": fmt.Sprintf("最近 7 天，每小时采样，预测未来 %d 天", days),
	})
}

// forecastRisk 依据当前值、趋势与预测值给出风险等级
func forecastRisk(f forecastItem) string {
	if f.Forecast7d >= 95 || f.ExhaustIn != "" {
		return "high"
	}
	if f.Forecast7d >= 85 || f.Current >= 85 {
		return "medium"
	}
	if f.Slope > 0.5 {
		return "medium"
	}
	return "stable"
}

func riskRank(r string) int {
	switch r {
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	}
	return 0
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }

// lastIndexByte 找最后一个字节的位置
func lastIndexByte(s string, b byte) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == b {
			return i
		}
	}
	return -1
}
