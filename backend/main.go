package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

func main() {
	// 启动时先校验 K8s 连接
	cl, err := getClients()
	if err != nil {
		log.Fatalf("K8s 客户端初始化失败: %v", err)
	}
	// 修复：ServerVersion() 在 apiserver 抖动时可能返回 nil + error，
	// 原代码忽略 error 后直接取 ver.GitVersion，会空指针 panic 导致进程崩溃。
	// 这里显式判空并给出默认值，保证版本探测失败时服务仍可正常启动。
	ver, verErr := cl.Discovery.ServerVersion()
	gitVersion := "unknown"
	if verErr != nil || ver == nil {
		log.Printf("警告：获取集群版本失败（apiserver 可能抖动）: %v，版本将显示为 unknown", verErr)
	} else {
		gitVersion = ver.GitVersion
	}
	log.Printf("已连接集群: %s, metrics-server: %v", gitVersion, cl.HasMetrics)

	// 后台协程：节点恢复 Ready 后自动解除"一键忽略"的静默
	go startIgnoreWatcher()

	// 后台协程：Informer 监听集群变更，实时推送拓扑到前端
	go startTopologyWatcher(cl)

	r := gin.Default()

	// CORS（开发环境前端独立端口时需要）
	r.Use(cors.New(cors.Config{
		AllowOrigins:     []string{"*"},
		AllowMethods:     []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Authorization"},
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: false,
		MaxAge:           3600,
	}))

	// 健康检查与配置（无需鉴权）
	r.GET("/api/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok", "version": gitVersion})
	})
	r.POST("/api/login", Login)

	// 以下都需要 JWT
	api := r.Group("/api")
	api.Use(AuthMiddleware())
	api.Use(RBACMiddleware())  // 角色权限：viewer 只读、operator 不能管用户、admin 全部
	api.Use(AuditMiddleware()) // 审计：记录成功写操作，不含请求体
	{
		api.GET("/registry", getRegistry)

		// 平台管理（对照企业级平台补齐：总览/用户/角色/审计/证书/设置）
		api.GET("/platform/overview", platformOverviewHandler)
		api.GET("/users", listUsersHandler)
		api.POST("/users", createUserHandler)
		api.PUT("/users/:username", updateUserHandler)
		api.DELETE("/users/:username", deleteUserHandler)
		api.POST("/users/:username/password", resetPasswordHandler)
		api.GET("/roles", listRolesHandler)
		api.GET("/audit", auditListHandler)
		api.GET("/certs", certsHandler)
		api.GET("/settings", settingsHandler)

		// 三方案融合能力层（云原生平台/边缘计算/全栈容灾）：
		// 读接口聚合 K8s / Prometheus / Harbor / 备份 / etcd 实测值；
		// 写接口仅登记演练与下发计划，双写平台审计与融合活动日志。
		api.GET("/fusion/overview", fusionOverviewHandler)
		api.GET("/fusion/dr", fusionDRHandler)
		api.POST("/fusion/dr/drill", fusionDrillCreate)
		api.GET("/fusion/edge", fusionEdgeHandler)
		api.POST("/fusion/edge/batch", fusionBatchCreate)
		api.GET("/fusion/dataservices", fusionDataServicesHandler)
		api.GET("/fusion/tenants", fusionTenantsHandler)
		api.GET("/fusion/activities", fusionActivitiesHandler)

		// 安全防御层：SSH 暴力破解审计监测 + 时段分析 + SRE 防护预案
		// 数字来自采集器落盘的 ssh-audit.json（实测），预案为人工配置；
		// 加固动作仅登记留痕，不在后端执行任何系统变更。
		api.GET("/security/ssh", securitySSHHandler)
		api.GET("/security/analysis", securityAnalysisHandler)
		api.GET("/security/playbook", securityPlaybookHandler)
		api.GET("/security/activities", securityActivitiesHandler)
		api.POST("/security/harden", securityHardenCreate)

		// 镜像仓库管理（当前为本地构建 + containerd 导入分发，支持查看/拉取/生成分发命令）
		api.GET("/imageregistry/overview", registryOverview)
		api.GET("/imageregistry/images", registryImages)
		api.POST("/imageregistry/pull", registryPull)
		api.POST("/imageregistry/commands", registryCommands)

		// Harbor 镜像仓库（部署于 master01 :18002，集中存储与分类管理）
		api.GET("/harbor/health", harborHealth)
		api.GET("/harbor/stats", harborStats)
		api.GET("/harbor/projects", harborProjects)
		api.GET("/harbor/repos", harborRepos)
		api.GET("/harbor/tags", harborArtifacts)
		api.POST("/harbor/pull", registryPull)

		api.GET("/overview", overview)
		api.GET("/nodes", nodes)
		api.GET("/namespaces", namespaceList)
		api.POST("/nodes/:name/:action", nodeAction)
		// 各节点告警忽略状态（map[节点名]bool），供节点管理页显示「已忽略」
		api.GET("/nodes-ignore-status", nodeIgnoreStatus)

		// 虚拟机电源管理（开机需经宿主机 vmrun 代理，见 vm_power.go）
		api.GET("/vm/health", vmAgentHealth)
		api.GET("/vm/list", vmList)
		api.POST("/vm/power", vmPower)

		// 通用资源 CRUD
		api.GET("/resources/:kind", listResources)
		api.GET("/resources/:kind/:namespace/:name", getResourceYAML)
		api.POST("/resources", applyResource)
		api.DELETE("/resources/:kind/:namespace/:name", deleteResource)
		api.POST("/resources/:kind/:namespace/:name/scale", scaleResource)
		api.POST("/resources/:kind/:namespace/:name/restart", restartWorkload)

		// Pod 日志
		api.GET("/pods/:namespace/:name/log", podLogs)
		api.GET("/pods/:namespace/:name/monitor", monitorPod)

		// 监控模块（Prometheus / node-exporter / 模板）
		api.GET("/monitor/overview", monitorOverview)
		api.GET("/monitor/alerts", monitorAlerts)
		api.GET("/monitor/alerts/active", monitorActiveAlerts)
		api.GET("/monitor/nodes", monitorNodeMetrics)
		api.GET("/monitor/targets", monitorTargets)
		api.GET("/monitor/templates", monitorTemplates)
		api.GET("/monitor/templates/guide", monitorTemplateGuide)
		api.GET("/monitor/templates/:name", monitorTemplateContent)
		api.POST("/monitor/templates/import", monitorTemplatesImport)
		api.DELETE("/monitor/templates/custom/:name", monitorTemplateDelete)
		api.GET("/monitor/dashboards", monitorDashboards)
		api.GET("/monitor/health", monitorHealth)

		// 网络拓扑：聚合 K8s 节点 + blackbox 网络探测 + 静态拓扑模型，只读无写操作
		api.GET("/network/topology", netTopology)

		// 监控中心「安全与流量」能力层：
		// traffic/attack/events 只读聚合 Prometheus + SSH 审计 + 留痕文件；
		// handle 只登记处置动作，双写 audit.jsonl 与 monitor-activities.jsonl，不执行系统变更。
		api.GET("/monitor/traffic", monitorTraffic)
		api.GET("/monitor/attack", monitorAttack)
		api.GET("/monitor/events", monitorEvents)
		api.GET("/monitor/snapshots", monitorSnapshots)
		api.POST("/monitor/handle", monitorHandleCreate)

		// 一键巡检报告
		api.GET("/report/data", reportData)
		api.GET("/report/export", reportExport)

		// AIOps 智能运维（代理集群内 AIOps 引擎）
		api.GET("/aiops/analysis", aiopsAnalysis)
		api.GET("/aiops/health", aiopsHealth)
		// —— AIOps v2：根因定位 / 动态基线 / 自愈剧本 / ChatOps（代理集群内引擎）——
		// 注意：/aiops/forecast 由 aiops_predict.go 的 aiopsForecastHandler 提供（勿重复注册）
		api.GET("/aiops/rca", aiopsProxy("/api/rca", 120*time.Second))
		api.GET("/aiops/baseline", aiopsProxy("/api/baseline", 120*time.Second))
		api.GET("/aiops/runbook", aiopsProxy("/api/runbook", 120*time.Second))
		api.POST("/aiops/runbook/execute", aiopsProxy("/api/runbook/execute", 60*time.Second))
		api.GET("/aiops/chat", aiopsProxy("/api/chat", 90*time.Second))
		api.GET("/aiops/chat/models", aiopsProxy("/api/chat/models", 10*time.Second))
		// 大模型配置在线管理（GET 查看脱敏配置 / POST 更新 Key 并持久化到引擎侧 Secret）
		api.GET("/aiops/chat/config", aiopsProxy("/api/chat/config", 10*time.Second))
		api.POST("/aiops/chat/config", aiopsProxy("/api/chat/config", 15*time.Second))
		// AIOps 增强层（平台侧补齐：数据底座/降噪/根因/预测/剧本/知识库）
		api.GET("/aiops/timeline", aiopsTimelineHandler)
		api.GET("/aiops/alerts", aiopsAlertsHandler)
		api.GET("/aiops/rootcause", aiopsRootCauseHandler)
		api.GET("/aiops/forecast", aiopsForecastHandler)
		api.GET("/aiops/playbooks", aiopsPlaybooksHandler)
		api.POST("/aiops/playbooks/:id/run", aiopsPlaybookRunHandler)
		api.GET("/aiops/knowledge", aiopsKnowledgeHandler)
		api.POST("/aiops/knowledge", aiopsKnowledgeHandler)
		api.POST("/aiops/ask", aiopsAskHandler)

		// ELK 日志中心（代理集群内 Elasticsearch）
		api.GET("/elk/health", elkHealth)
		api.GET("/elk/indices", elkIndices)
		api.GET("/elk/namespaces", elkNamespaces)
		api.GET("/elk/pods", elkPods)
		api.GET("/elk/search", elkSearch)

		// CI/CD 持续集成（代理 Jenkins :30040，触发构建会写审计）
		api.GET("/cicd/health", cicdHealth)
		api.GET("/cicd/jobs", cicdJobs)
		api.GET("/cicd/job/:name/builds", cicdBuilds)
		api.GET("/cicd/job/:name/build/:num/stages", cicdStages)
		api.GET("/cicd/job/:name/build/:num/log", cicdLog)
		api.POST("/cicd/job/:name/build", cicdTrigger)

		// etcd 存储监控（直连各 master 的 2381 metrics，不依赖 Prometheus）
		api.GET("/etcd/storage", etcdStorage)

		// 集群升级助手（评估/方案导出/版本知识库）与组件备份
		api.GET("/upgrade/plan", upgradePlan)
		api.GET("/upgrade/assessment", upgradeAssessment)
		api.GET("/upgrade/export", upgradeExport)
		api.POST("/backup/run", backupRun)
		api.GET("/backup/list", backupList)
		api.GET("/backup/retention", backupRetentionHandler)
		api.POST("/backup/retention", backupRetentionHandler)
		api.POST("/backup/cleanup", backupCleanupHandler)

		// 服务拓扑与关联分析（架构图 + 用途说明 + 删除预览/级联删除）
		api.GET("/topology", topologyHandler)
		api.GET("/topology/preview", previewDeleteHandler)
		api.POST("/topology/delete", deleteCascadeHandler)
		// 单对象运维详情（概要/规格/事件/关联/YAML）
		api.GET("/topology/detail", topologyDetailHandler)

		// Helm 应用管理：纳管集群 Release + /opt/helm-charts 本地 Chart 仓库（helm_manage.go）
		api.GET("/helm/releases", helmReleases)
		api.GET("/helm/releases/:namespace/:name/overview", helmReleaseOverview)
		api.GET("/helm/releases/:namespace/:name/history", helmReleaseHistory)
		api.GET("/helm/releases/:namespace/:name/values", helmReleaseValues)
		api.GET("/helm/releases/:namespace/:name/manifest", helmReleaseManifest)
		api.POST("/helm/releases/:namespace/:name/rollback", helmRollback)
		api.POST("/helm/releases/:namespace/:name/uninstall", helmUninstall)
		api.GET("/helm/charts", helmCharts)
		api.GET("/helm/valuesfile", helmValuesFile)
		api.POST("/helm/valuesfile", helmSaveValuesFile)
		api.POST("/helm/sync", helmSync)
		api.POST("/helm/sync-all", helmSyncAll)
		// Helm 备份中心：Release 全关联信息快照（helm_backup.go）
		api.POST("/helm/releases/:namespace/:name/backup", helmBackupCreate)
		api.POST("/helm/backup-all", helmBackupAll)
		api.GET("/helm/backups", helmBackupList)
		api.GET("/helm/backups/file", helmBackupFile)
		api.GET("/helm/backups/download", helmBackupDownload)
		api.DELETE("/helm/backups", helmBackupDelete)
		api.GET("/helm/backup-status", helmBackupStatus)
	}

	// WebSocket：实时拓扑推送（浏览器无法给 WebSocket 加 Authorization 头，单独鉴权）
	r.GET("/api/topology/watch", topologyWatchHandler)

	// 静态文件服务：如果前端已构建到 static/ 目录，则 SPA 路由回退到 index.html
	staticDir := "static"
	if env := os.Getenv("STATIC_DIR"); env != "" {
		staticDir = env
	}
	if _, err := os.Stat(filepath.Join(staticDir, "index.html")); err == nil {
		log.Printf("静态文件目录: %s", staticDir)
		r.NoRoute(func(c *gin.Context) {
			p := c.Request.URL.Path
			if strings.HasPrefix(p, "/api/") {
				c.JSON(http.StatusNotFound, gin.H{"error": "API 不存在"})
				return
			}
			// 尝试直接提供文件
			full := filepath.Join(staticDir, filepath.Clean(p))
			if info, e := os.Stat(full); e == nil && !info.IsDir() {
				c.File(full)
				return
			}
			c.File(filepath.Join(staticDir, "index.html"))
		})
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	addr := "0.0.0.0:" + port
	log.Printf("K8s Manager 启动于 http://%s", addr)
	if err := r.Run(addr); err != nil {
		log.Fatalf("服务启动失败: %v", err)
	}
	fmt.Println("服务已退出")
}
