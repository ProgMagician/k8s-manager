package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

// =============================================================================
// ELK 日志中心代理层
//   管理平台后端代理集群内 Elasticsearch。
//   默认用 Service ClusterIP（10.96.0.13:9200），任意节点可达、
//   不绑定 master01 的 NodePort——master01 关机时日志中心仍可用。
//   前端只访问管理平台，避免暴露内部地址并复用 JWT 鉴权。
//   ES 不可用时返回降级错误，不影响平台其它功能。
// =============================================================================

var esURL = envOr("ELASTICSEARCH_URL", "http://10.96.0.13:9200")
var esIndex = envOr("ES_INDEX_PATTERN", "k8s-logs-*")

// esDo 统一执行 ES 请求，返回响应体、状态码、错误
func esDo(method, path string, body []byte) ([]byte, int, error) {
	var r io.Reader
	if len(body) > 0 {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, strings.TrimRight(esURL, "/")+path, r)
	if err != nil {
		return nil, 0, err
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := monitorHTTP.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	return data, resp.StatusCode, err
}

// esUnavailable 统一降级响应
func esUnavailable(c *gin.Context, err error, code int) {
	msg := "Elasticsearch 不可用"
	if err != nil {
		msg += ": " + err.Error()
	} else if code != 0 {
		msg += fmt.Sprintf(" (HTTP %d)", code)
	}
	c.JSON(http.StatusServiceUnavailable, gin.H{"ok": false, "error": msg})
}

// elkHealth 集群健康 + 索引概况
func elkHealth(c *gin.Context) {
	data, code, err := esDo("GET", "/_cluster/health", nil)
	if err != nil || code != http.StatusOK {
		esUnavailable(c, err, code)
		return
	}
	var h map[string]interface{}
	if e := json.Unmarshal(data, &h); e != nil {
		esUnavailable(c, e, 0)
		return
	}
	// 统计日志索引数量与文档总量
	idxData, _, _ := esDo("GET", "/_cat/indices/"+esIndex+"?format=json", nil)
	var idxs []map[string]interface{}
	_ = json.Unmarshal(idxData, &idxs)
	var docs int64
	for _, ix := range idxs {
		if v, ok := ix["docs.count"].(string); ok {
			if n, e := strconv.ParseInt(v, 10, 64); e == nil {
				docs += n
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"ok":               true,
		"status":           h["status"],
		"nodes":            h["number_of_nodes"],
		"activeShards":     h["active_shards"],
		"unassignedShards": h["unassigned_shards"],
		"indexCount":       len(idxs),
		"totalDocs":        docs,
		"url":              esURL,
	})
}

// elkIndices 日志索引列表（名称/文档数/大小）
func elkIndices(c *gin.Context) {
	data, code, err := esDo("GET", "/_cat/indices/"+esIndex+"?format=json&s=index:desc", nil)
	if err != nil || code != http.StatusOK {
		esUnavailable(c, err, code)
		return
	}
	var raw []map[string]interface{}
	if e := json.Unmarshal(data, &raw); e != nil {
		esUnavailable(c, e, 0)
		return
	}
	items := make([]gin.H, 0, len(raw))
	for _, ix := range raw {
		items = append(items, gin.H{
			"index":  ix["index"],
			"docs":   ix["docs.count"],
			"size":   ix["store.size"],
			"health": ix["health"],
		})
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "items": items})
}

// elkNamespaces 近 24h 各命名空间日志量（用于下拉框与分布图）
func elkNamespaces(c *gin.Context) {
	dsl := `{"size":0,"query":{"range":{"@timestamp":{"gte":"now-24h"}}},"aggs":{"ns":{"terms":{"field":"kubernetes.namespace_name.keyword","size":30}}}}`
	data, code, err := esDo("POST", "/"+esIndex+"/_search", []byte(dsl))
	if err != nil || code != http.StatusOK {
		esUnavailable(c, err, code)
		return
	}
	var resp map[string]interface{}
	if e := json.Unmarshal(data, &resp); e != nil {
		esUnavailable(c, e, 0)
		return
	}
	items := make([]gin.H, 0)
	if aggs, ok := resp["aggregations"].(map[string]interface{}); ok {
		if ns, ok := aggs["ns"].(map[string]interface{}); ok {
			if buckets, ok := ns["buckets"].([]interface{}); ok {
				for _, b := range buckets {
					bm, _ := b.(map[string]interface{})
					items = append(items, gin.H{"name": bm["key"], "count": bm["doc_count"]})
				}
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "items": items})
}

// elkPods 近 24h 有日志的 Pod 列表（用于下拉框，带日志量）
// 支持 namespace 查询参数：选定命名空间后只返回该命名空间下的 Pod，避免重名混淆
func elkPods(c *gin.Context) {
	namespace := c.Query("namespace")
	filter := []interface{}{
		map[string]interface{}{"range": map[string]interface{}{"@timestamp": map[string]interface{}{"gte": "now-24h"}}},
	}
	if namespace != "" {
		filter = append(filter, map[string]interface{}{
			"term": map[string]interface{}{"kubernetes.namespace_name.keyword": namespace},
		})
	}
	dsl := map[string]interface{}{
		"size":  0,
		"query": map[string]interface{}{"bool": map[string]interface{}{"filter": filter}},
		"aggs": map[string]interface{}{
			"pods": map[string]interface{}{
				"terms": map[string]interface{}{
					"field": "kubernetes.pod_name.keyword",
					"size":  1000,
					"order": map[string]interface{}{"_count": "desc"},
				},
			},
		},
	}
	body, _ := json.Marshal(dsl)
	data, code, err := esDo("POST", "/"+esIndex+"/_search", body)
	if err != nil || code != http.StatusOK {
		esUnavailable(c, err, code)
		return
	}
	var resp map[string]interface{}
	if e := json.Unmarshal(data, &resp); e != nil {
		esUnavailable(c, e, 0)
		return
	}
	items := make([]gin.H, 0)
	if aggs, ok := resp["aggregations"].(map[string]interface{}); ok {
		if pods, ok := aggs["pods"].(map[string]interface{}); ok {
			if buckets, ok := pods["buckets"].([]interface{}); ok {
				for _, b := range buckets {
					bm, _ := b.(map[string]interface{})
					items = append(items, gin.H{"name": bm["key"], "count": bm["doc_count"]})
				}
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "items": items})
}

// elkSearch 日志检索（关键词/命名空间/Pod/级别/时间范围 + 分页）
func elkSearch(c *gin.Context) {
	q := c.Query("q")
	namespace := c.Query("namespace")
	pod := c.Query("pod")
	level := c.Query("level")
	rng := c.DefaultQuery("range", "1h")
	from, _ := strconv.Atoi(c.DefaultQuery("from", "0"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "100"))
	if size < 1 || size > 1000 {
		size = 100
	}
	if from < 0 {
		from = 0
	}

	// 时间范围白名单，避免注入任意 ES 时间表达式
	validRanges := map[string]bool{"15m": true, "1h": true, "6h": true, "24h": true, "7d": true, "30d": true}
	if !validRanges[rng] {
		rng = "1h"
	}

	must := make([]interface{}, 0)
	if q != "" {
		must = append(must, map[string]interface{}{
			"query_string": map[string]interface{}{"query": q, "default_field": "message"},
		})
	}
	if namespace != "" {
		must = append(must, map[string]interface{}{
			"match_phrase": map[string]interface{}{"kubernetes.namespace_name": namespace},
		})
	}
	if pod != "" {
		must = append(must, map[string]interface{}{
			"match_phrase": map[string]interface{}{"kubernetes.pod_name": pod},
		})
	}
	if level != "" {
		must = append(must, map[string]interface{}{
			"match_phrase": map[string]interface{}{"message": level},
		})
	}

	boolQ := map[string]interface{}{
		"filter": []interface{}{
			map[string]interface{}{"range": map[string]interface{}{"@timestamp": map[string]interface{}{"gte": "now-" + rng}}},
		},
	}
	if len(must) > 0 {
		boolQ["must"] = must
	}
	dsl := map[string]interface{}{
		"from":  from,
		"size":  size,
		"sort":  []interface{}{map[string]interface{}{"@timestamp": map[string]interface{}{"order": "desc"}}},
		"query": map[string]interface{}{"bool": boolQ},
	}
	body, _ := json.Marshal(dsl)

	data, code, err := esDo("POST", "/"+esIndex+"/_search", body)
	if err != nil || code != http.StatusOK {
		esUnavailable(c, err, code)
		return
	}
	var resp map[string]interface{}
	if e := json.Unmarshal(data, &resp); e != nil {
		esUnavailable(c, e, 0)
		return
	}

	total := int64(0)
	hitsOut := make([]gin.H, 0)
	if hitsObj, ok := resp["hits"].(map[string]interface{}); ok {
		if tv, ok := hitsObj["total"].(map[string]interface{}); ok {
			if n, ok := tv["value"].(float64); ok {
				total = int64(n)
			}
		}
		if hits, ok := hitsObj["hits"].([]interface{}); ok {
			for _, item := range hits {
				im, _ := item.(map[string]interface{})
				src, _ := im["_source"].(map[string]interface{})
				k8s, _ := src["kubernetes"].(map[string]interface{})
				hitsOut = append(hitsOut, gin.H{
					"time":      src["@timestamp"],
					"message":   src["message"],
					"stream":    src["stream"],
					"namespace": k8s["namespace_name"],
					"pod":       k8s["pod_name"],
					"container": k8s["container_name"],
					"node":      k8s["host"],
				})
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"ok":    true,
		"total": total,
		"from":  from,
		"size":  size,
		"took":  resp["took"],
		"hits":  hitsOut,
	})
}
