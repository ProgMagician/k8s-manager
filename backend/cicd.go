package main

// CI/CD 持续集成：对接 Jenkins（NodePort 30040，部署于 blog 命名空间）。
// 后端代理 Jenkins API，前端只需访问管理平台，避免跨域与暴露内部地址。
// Jenkins 当前为 Unsecured 无认证模式，但 CSRF crumb 仍然启用：
// 触发构建必须先取 crumb 并用同一 cookie 会话携带，否则 403。
// 地址通过环境变量覆盖：JENKINS_URL。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"time"

	"github.com/gin-gonic/gin"
)

func jenkinsBase() string {
	if v := os.Getenv("JENKINS_URL"); v != "" {
		return stringsTrimRightSlash(v)
	}
	return "http://192.0.2.11:30040"
}

func stringsTrimRightSlash(s string) string {
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}

// jenkinsClient 带 cookie 会话的 HTTP 客户端（crumb 校验要求 crumb 与请求同会话）
func jenkinsClient(timeout time.Duration) (*http.Client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	return &http.Client{Timeout: timeout, Jar: jar}, nil
}

// jenkinsGet 请求 Jenkins API 并解析 JSON
func jenkinsGet(path string, timeout time.Duration, result interface{}) error {
	client, err := jenkinsClient(timeout)
	if err != nil {
		return err
	}
	resp, err := client.Get(jenkinsBase() + path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("jenkins api %s => %d: %s", path, resp.StatusCode, truncateStr(string(body), 200))
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(body, result)
}

// cicdHealth Jenkins 连接健康（供前端显示连接状态）
func cicdHealth(c *gin.Context) {
	client, err := jenkinsClient(6 * time.Second)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"ok": false, "error": err.Error(), "url": jenkinsBase()})
		return
	}
	resp, err := client.Get(jenkinsBase() + "/api/json")
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"ok": false, "error": err.Error(), "url": jenkinsBase()})
		return
	}
	defer resp.Body.Close()
	ver := resp.Header.Get("X-Jenkins")
	c.JSON(http.StatusOK, gin.H{
		"ok":      resp.StatusCode == http.StatusOK,
		"version": ver,
		"url":     jenkinsBase(),
	})
}

// ---- Jenkins 数据结构（只取前端需要的字段） ----

type jenkinsParamDef struct {
	Name                string `json:"name"`
	Type                string `json:"type"`
	Description         string `json:"description"`
	DefaultValue        *struct {
		Value string `json:"value"`
	} `json:"defaultParameterValue"`
	Choices []string `json:"choices"`
}

type jenkinsLastBuild struct {
	Number    int    `json:"number"`
	Building  bool   `json:"building"`
	Result    string `json:"result"` // 进行中为 null
	Timestamp int64  `json:"timestamp"`
	Duration  int64  `json:"duration"`
	URL       string `json:"url"`
}

type jenkinsJob struct {
	Name      string           `json:"name"`
	Color     string           `json:"color"` // blue/red/yellow/disabled/notbuilt，构建中带 _anime 后缀
	URL       string           `json:"url"`
	LastBuild *jenkinsLastBuild `json:"lastBuild"`
	Property  []struct {
		ParameterDefinitions []jenkinsParamDef `json:"parameterDefinitions"`
	} `json:"property"`
}

type jenkinsBuild struct {
	Number    int    `json:"number"`
	Building  bool   `json:"building"`
	Result    string `json:"result"`
	Timestamp int64  `json:"timestamp"`
	Duration  int64  `json:"duration"`
	URL       string `json:"url"`
}

// cicdJobs 流水线任务列表（含参数定义、最近一次构建状态）
// 注意：tree 查询里的 []{} 必须预编码为 %5B %5D %7B %7D，
// 实测裸括号经 HTTP 传输后 Jenkins 会直接断连（无响应）。
func cicdJobs(c *gin.Context) {
	var parsed struct {
		Jobs []jenkinsJob `json:"jobs"`
	}
	if err := jenkinsGet("/api/json?tree=jobs%5Bname,color,url,lastBuild%5Bnumber,building,result,timestamp,duration,url%5D,property%5BparameterDefinitions%5Bname,type,defaultParameterValue%5Bvalue%5D,description,choices%5D%5D%5D", 15*time.Second, &parsed); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Jenkins 不可用: " + err.Error()})
		return
	}
	items := make([]map[string]interface{}, 0, len(parsed.Jobs))
	for _, j := range parsed.Jobs {
		item := map[string]interface{}{
			"name":      j.Name,
			"color":     j.Color,
			"building":  j.Color != "" && len(j.Color) > 6 && j.Color[len(j.Color)-6:] == "_anime",
			"lastBuild": j.LastBuild,
		}
		// 展开参数定义（参数化构建需要）
		params := []jenkinsParamDef{}
		for _, p := range j.Property {
			if len(p.ParameterDefinitions) > 0 {
				params = append(params, p.ParameterDefinitions...)
			}
		}
		item["parameters"] = params
		items = append(items, item)
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items), "url": jenkinsBase()})
}

// cicdBuilds 某任务的构建历史（最近 30 条）
func cicdBuilds(c *gin.Context) {
	name := c.Param("name")
	var parsed struct {
		Builds []jenkinsBuild `json:"builds"`
	}
	path := fmt.Sprintf("/job/%s/api/json?tree=builds%%5Bnumber,building,result,timestamp,duration,url%%5D%%7B0,30%%7D", url.PathEscape(name))
	if err := jenkinsGet(path, 15*time.Second, &parsed); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "获取构建历史失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": parsed.Builds, "job": name})
}

// cicdStages 某次构建的阶段视图（Pipeline stages，wfapi）
func cicdStages(c *gin.Context) {
	name := c.Param("name")
	num := c.Param("num")
	var raw map[string]interface{}
	path := fmt.Sprintf("/job/%s/%s/wfapi/describe", url.PathEscape(name), url.PathEscape(num))
	if err := jenkinsGet(path, 15*time.Second, &raw); err != nil {
		// 非 Pipeline 任务没有 wfapi，降级为空列表而非报错
		c.JSON(http.StatusOK, gin.H{"stages": []interface{}{}, "unsupported": true})
		return
	}
	c.JSON(http.StatusOK, gin.H{"stages": raw["stages"], "name": raw["name"], "status": raw["status"], "durationMillis": raw["durationMillis"]})
}

// cicdLog 某次构建的控制台日志（文本直出，支持 ?tail=N 截尾）
func cicdLog(c *gin.Context) {
	name := c.Param("name")
	num := c.Param("num")
	client, err := jenkinsClient(20 * time.Second)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	resp, err := client.Get(fmt.Sprintf("%s/job/%s/%s/consoleText", jenkinsBase(), url.PathEscape(name), url.PathEscape(num)))
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Jenkins 不可用: " + err.Error()})
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	text := string(body)
	// tail 参数：只保留最后 N 行（默认全量，前端日志窗口自动滚动到底）
	if t := c.Query("tail"); t != "" {
		var n int
		if _, err := fmt.Sscanf(t, "%d", &n); err == nil && n > 0 && n < 5000 {
			lines := bytes.Split(body, []byte("\n"))
			if len(lines) > n {
				lines = lines[len(lines)-n:]
			}
			text = string(bytes.Join(lines, []byte("\n")))
		}
	}
	c.Header("Content-Type", "text/plain; charset=utf-8")
	c.String(http.StatusOK, text)
}

// cicdTrigger 触发构建：自动处理 CSRF crumb（同 cookie 会话），支持参数化构建。
// 请求体可选 {"parameters": {"SONAR_URL": "...", ...}}
func cicdTrigger(c *gin.Context) {
	name := c.Param("name")

	// 解析可选参数
	var body struct {
		Parameters map[string]string `json:"parameters"`
	}
	_ = c.ShouldBindJSON(&body) // 无请求体也允许（非参数化任务）

	client, err := jenkinsClient(30 * time.Second)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}

	// 1. 取 crumb（与后续 POST 同 cookie 会话）
	var crumb struct {
		Field string `json:"crumbRequestField"`
		Value string `json:"crumb"`
	}
	respCrumb, err := client.Get(jenkinsBase() + "/crumbIssuer/api/json")
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "获取 Jenkins crumb 失败: " + err.Error()})
		return
	}
	data, _ := io.ReadAll(io.LimitReader(respCrumb.Body, 1<<20))
	respCrumb.Body.Close()
	if respCrumb.StatusCode != http.StatusOK {
		c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("获取 crumb => %d: %s", respCrumb.StatusCode, truncateStr(string(data), 200))})
		return
	}
	if err := json.Unmarshal(data, &crumb); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "解析 crumb 失败: " + err.Error()})
		return
	}

	// 2. 组装触发请求：有参数走 buildWithParameters，否则普通 build
	target := fmt.Sprintf("%s/job/%s/build", jenkinsBase(), url.PathEscape(name))
	if len(body.Parameters) > 0 {
		v := url.Values{}
		for k, val := range body.Parameters {
			v.Set(k, val)
		}
		target = fmt.Sprintf("%s/job/%s/buildWithParameters?%s", jenkinsBase(), url.PathEscape(name), v.Encode())
	}
	req, err := http.NewRequest("POST", target, nil)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	if crumb.Field != "" {
		req.Header.Set(crumb.Field, crumb.Value)
	}
	resp, err := client.Do(req)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "触发构建失败: " + err.Error()})
		return
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<20))

	// Jenkins 触发成功返回 201；403=crumb 问题；400=参数不匹配
	switch resp.StatusCode {
	case http.StatusCreated, http.StatusOK, http.StatusFound:
		recordAudit(c, "cicd.build", name, fmt.Sprintf("触发流水线构建（HTTP %d）", resp.StatusCode))
		c.JSON(http.StatusOK, gin.H{
			"message": fmt.Sprintf("已触发 %s 构建（HTTP %d），可在构建历史中查看进度", name, resp.StatusCode),
			"code":    resp.StatusCode,
		})
	default:
		c.JSON(http.StatusBadGateway, gin.H{
			"error": fmt.Sprintf("Jenkins 返回 HTTP %d（400=参数不匹配，403=CSRF 校验失败）", resp.StatusCode),
		})
	}
}
