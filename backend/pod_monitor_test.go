package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"time"
)

func TestPodWindow(t *testing.T) {
	now := int64(1800000000)
	for _, q := range []string{"start=1&end=1800000000", "start=100&end=90", "time=1800000100", "step=0", "step=NaN", "start=1799990000", "start=1799990000&end=1800000000&time=1800000000", "start=1799900000&end=1800000000&step=15"} {
		v, _ := url.ParseQuery(q)
		if _, err := parsePodWindow(v, now); err == nil {
			t.Errorf("应拒绝 %s", q)
		}
	}
	v, _ := url.ParseQuery("start=1799996400&end=1800000000&step=60")
	w, err := parsePodWindow(v, now)
	if err != nil || !w.Range || w.Step != 60 {
		t.Fatal(w, err)
	}
}

func TestPodQueryScope(t *testing.T) {
	q := podQueries("monitoring", "demo")
	for key, expr := range q {
		if strings.Contains(expr, "node_") || !strings.Contains(expr, `namespace="monitoring",pod="demo"`) || !strings.Contains(expr, "max by") {
			t.Errorf("%s 查询口径错误: %s", key, expr)
		}
	}
	if !strings.Contains(q["networkRx"], `container=~"POD|",interface="eth0"`) || strings.Contains(q["networkRx"], "by (namespace,pod,container") {
		t.Fatal("网络应按共享接口去重，包含无 container 标签的 infra")
	}
	if !strings.Contains(q["diskRead"], `device="/dev/sda"`) || !strings.Contains(q["diskRead"], `container!=""`) {
		t.Fatal("磁盘不能叠加物理与 dm 层或父 cgroup")
	}
}

func TestPodMetricParsing(t *testing.T) {
	old := prometheusURL
	defer func() { prometheusURL = old }()
	cases := []struct {
		body   string
		code   int
		status string
		value  *float64
	}{
		{`{"status":"success","data":{"resultType":"vector","result":[{"value":[1800000000,"0"]}]}}`, 200, "ok", floatPtr(0)},
		{`{"status":"success","data":{"resultType":"vector","result":[]}}`, 200, "not_available", nil},
		{`{"status":"success","data":{"resultType":"vector","result":[{"value":[1800000000,"NaN"]}]}}`, 200, "not_available", nil},
		{`{"status":"error","error":"bad query"}`, 200, "error", nil},
		{`unavailable`, 503, "error", nil},
	}
	for _, tc := range cases {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("timeout") != "8s" {
				t.Error("缺查询超时")
			}
			w.WriteHeader(tc.code)
			w.Write([]byte(tc.body))
		}))
		prometheusURL = s.URL
		m := queryPodMetric(context.Background(), "sum(test)", podWindow{End: 1800000000, Step: 60})
		if m.Status != tc.status || (m.Current == nil) != (tc.value == nil) {
			t.Errorf("结果不符: %+v", m)
		}
		s.Close()
	}
}
func TestPodRouteAuthAndValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	group := r.Group("/api", AuthMiddleware())
	group.GET("/pods/:namespace/:name/monitor", monitorPod)
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": "test", "exp": time.Now().Add(time.Minute).Unix()}).SignedString(jwtSecret)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path string
		auth bool
		code int
	}{
		{"/api/pods/default/demo/monitor", false, 401},
		{"/api/pods/bad%22name/demo/monitor", true, 400},
		{"/api/pods/default/demo/monitor?step=0", true, 400},
		{"/api/pods/default/demo/monitor?start=1&end=2&step=1", true, 400},
	} {
		req := httptest.NewRequest("GET", tc.path, nil)
		if tc.auth {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != tc.code {
			t.Errorf("%s: 得到 %d，期望 %d", tc.path, w.Code, tc.code)
		}
	}
}

func floatPtr(v float64) *float64 { return &v }

func TestPodRangeAndCancellation(t *testing.T) {
	old := prometheusURL
	defer func() { prometheusURL = old }()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query_range" || r.URL.Query().Get("step") != "60" || r.URL.Query().Get("time") != "" {
			t.Error("范围参数错误")
		}
		w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{"values":[[1799999880,"2"],[1799999940,"+Inf"],[1800000000,"3"]]}]}}`))
	}))
	defer s.Close()
	prometheusURL = s.URL
	m := queryPodMetric(context.Background(), "test", podWindow{Start: 1799999880, End: 1800000000, Step: 60, Range: true})
	if m.Current == nil || *m.Current != 3 || len(m.Points) != 3 || m.Points[1][1].(*float64) != nil {
		t.Fatalf("范围解析失败: %+v", m)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if queryPodMetric(ctx, "test", podWindow{End: 1800000000, Step: 60}).Status != "error" {
		t.Fatal("取消未生效")
	}
}
