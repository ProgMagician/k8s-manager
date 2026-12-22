# API 接口文档

> 共 **135 个路由**，全部由 `backend/main.go` 注册。除 `/api/health` 与 `/api/login` 外均需 JWT，并依次经过 RBAC 与审计中间件。

---

## 1. 通用约定

### 1.1 基础路径与鉴权

| 项 | 说明 |
|---|---|
| Base URL | `http://<HOST>:<PORT>` |
| 请求/响应格式 | `application/json`（部分导出接口返回文件流） |
| 公开接口 | `GET /api/health`、`POST /api/login` |
| 鉴权方式 | `Authorization: Bearer <JWT>`（登录返回，有效期 8 小时） |
| WebSocket | `GET /api/topology/watch?namespace=<ns>&token=<JWT>`（浏览器无法设置自定义头，故用 query 传参） |
| 角色校验 | `viewer` 仅 GET；`operator` 可写但不可管用户；`admin` 全部 |

### 1.2 登录与调用示例

```bash
# 1. 登录（密码仅在当前命令中使用，勿落盘或写入脚本）
curl -s -X POST http://127.0.0.1:<PORT>/api/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"<ADMIN_USER>","password":"<YOUR_PASSWORD>"}'
# 返回：{"token":"<JWT>","username":"...","role":"admin","displayName":"...","expiresIn":28800}

# 2. 查询集群概览
curl -s -H "Authorization: Bearer <JWT>" \
  http://127.0.0.1:<PORT>/api/overview

# 3. 查询指定命名空间 Deployment
curl -s -H "Authorization: Bearer <JWT>" \
  "http://127.0.0.1:<PORT>/api/resources/deployments?namespace=default"

# 4. 扩缩容
curl -s -X POST -H "Authorization: Bearer <JWT>" \
  -H 'Content-Type: application/json' \
  -d '{"replicas":3}' \
  http://127.0.0.1:<PORT>/api/resources/deployments/default/<NAME>/scale

# 5. 查看 Pod 日志
curl -s -H "Authorization: Bearer <JWT>" \
  "http://127.0.0.1:<PORT>/api/pods/default/<NAME>/log?tail=200"
```

### 1.3 错误响应

| HTTP 状态码 | 含义 |
|---|---|
| 400 | 请求参数错误 |
| 401 | 未提供令牌 / 令牌无效或过期 / 用户已停用 |
| 403 | 角色权限不足 |
| 404 | 资源或 API 不存在 |
| 500 | 上游系统或集群处理失败（响应中含 `error` 字段） |

### 1.4 审计与脱敏约定

- 所有成功写操作与登录行为由 `AuditMiddleware` 记录，**只保存方法、路径、操作者与结果，不记录请求体**。
- `Secret` 相关接口只返回名称、类型与键数量，**不返回密钥值**。
- 安全防御、监控处置、融合演练类 POST 接口**只登记动作与留痕，不直接执行宿主机系统变更**。

---

## 2. 接口清单

### 认证与基础（5）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/health` | 健康检查与集群版本 [无（公开）] |
| POST | `/api/login` | 登录获取 JWT [无（公开）] |
| GET | `/api/nodes-ignore-status` | 各节点告警忽略状态（节点名 → bool） [JWT] |
| GET | `/api/report/data` | 一键巡检报告数据 [JWT] |
| GET | `/api/report/export` | 导出巡检报告 [JWT] |

### 集群概览与节点（5）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/registry` | 资源类型元数据注册表 [JWT] |
| GET | `/api/overview` | 集群概览（节点/Pod/命名空间/资源用量） [JWT] |
| GET | `/api/nodes` | 节点列表（含指标） [JWT] |
| GET | `/api/namespaces` | 命名空间列表 [JWT] |
| POST | `/api/nodes/:name/:action` | 节点 cordon / uncordon 等调度操作 [JWT] |

### 平台治理（10）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/platform/overview` | 平台总览 [JWT] |
| GET | `/api/users` | 用户列表 [JWT · admin] |
| POST | `/api/users` | 创建用户 [JWT · admin] |
| PUT | `/api/users/:username` | 修改用户（角色/启用状态/显示名） [JWT · admin] |
| DELETE | `/api/users/:username` | 删除用户 [JWT · admin] |
| POST | `/api/users/:username/password` | 重置密码 [JWT · admin] |
| GET | `/api/roles` | 内置角色列表 [JWT] |
| GET | `/api/audit` | 审计日志查询 [JWT] |
| GET | `/api/certs` | TLS 证书有效期汇总 [JWT] |
| GET | `/api/settings` | 平台设置与集成状态 [JWT] |

### 云原生融合中心（8）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/fusion/overview` | 能力全景（聚合实测值） [JWT] |
| GET | `/api/fusion/dr` | 六层容灾视图 [JWT] |
| POST | `/api/fusion/dr/drill` | 登记容灾演练计划（仅留痕） [JWT] |
| GET | `/api/fusion/edge` | 边缘站点视图 [JWT] |
| POST | `/api/fusion/edge/batch` | 登记批量下发计划（仅留痕） [JWT] |
| GET | `/api/fusion/dataservices` | 数据服务状态 [JWT] |
| GET | `/api/fusion/tenants` | 租户与命名空间配额 [JWT] |
| GET | `/api/fusion/activities` | 融合活动日志 [JWT] |

### SSH 安全防御（5）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/security/ssh` | SSH 攻击审计总览 [JWT] |
| GET | `/api/security/analysis` | 时段分布与根因分析 [JWT] |
| GET | `/api/security/playbook` | 防护预案 [JWT] |
| GET | `/api/security/activities` | 加固登记记录 [JWT] |
| POST | `/api/security/harden` | 登记加固动作（不执行系统变更） [JWT] |

### 镜像与 Harbor（10）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/imageregistry/overview` | 本地镜像仓库概览 [JWT] |
| GET | `/api/imageregistry/images` | 镜像列表 [JWT] |
| POST | `/api/imageregistry/pull` | 触发拉取镜像 [JWT] |
| POST | `/api/imageregistry/commands` | 生成 containerd 导入分发命令 [JWT] |
| GET | `/api/harbor/health` | Harbor 健康检查 [JWT] |
| GET | `/api/harbor/stats` | Harbor 统计 [JWT] |
| GET | `/api/harbor/projects` | Harbor 项目列表 [JWT] |
| GET | `/api/harbor/repos` | Harbor 仓库列表 [JWT] |
| GET | `/api/harbor/tags` | Harbor 制品 Tag 列表 [JWT] |
| POST | `/api/harbor/pull` | 拉取 Harbor 镜像 [JWT] |

### 虚拟机电源（3）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/vm/health` | 宿主机电源代理健康检查 [JWT] |
| GET | `/api/vm/list` | 虚拟机列表与电源状态 [JWT] |
| POST | `/api/vm/power` | 开机/关机/重启（经宿主机代理） [JWT] |

### 通用资源与 Pod（8）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/resources/:kind` | 资源列表（支持 `namespace` 过滤） [JWT] |
| GET | `/api/resources/:kind/:namespace/:name` | 资源原始 YAML [JWT] |
| POST | `/api/resources` | 创建/应用资源（支持多文档 YAML） [JWT] |
| DELETE | `/api/resources/:kind/:namespace/:name` | 删除资源 [JWT] |
| POST | `/api/resources/:kind/:namespace/:name/scale` | 扩缩容 [JWT] |
| POST | `/api/resources/:kind/:namespace/:name/restart` | 滚动重启 [JWT] |
| GET | `/api/pods/:namespace/:name/log` | Pod 日志（支持 `tail` 参数） [JWT] |
| GET | `/api/pods/:namespace/:name/monitor` | 单 Pod 实时指标 [JWT] |

### 监控与巡检（19）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/monitor/overview` | 监控总览 [JWT] |
| GET | `/api/monitor/alerts` | 告警列表 [JWT] |
| GET | `/api/monitor/alerts/active` | 活跃告警 [JWT] |
| GET | `/api/monitor/nodes` | 节点指标 [JWT] |
| GET | `/api/monitor/targets` | Prometheus Target 状态 [JWT] |
| GET | `/api/monitor/templates` | 监控模板列表 [JWT] |
| GET | `/api/monitor/templates/guide` | 模板导入指引 [JWT] |
| GET | `/api/monitor/templates/:name` | 模板内容 [JWT] |
| POST | `/api/monitor/templates/import` | 导入自定义模板 [JWT] |
| DELETE | `/api/monitor/templates/custom/:name` | 删除自定义模板 [JWT] |
| GET | `/api/monitor/dashboards` | Grafana 看板入口 [JWT] |
| GET | `/api/monitor/health` | 监控组件健康状态 [JWT] |
| GET | `/api/network/topology` | 网络拓扑（聚合 K8s 节点 + 探测 + 静态模型，只读） [JWT] |
| GET | `/api/monitor/traffic` | 流量与安全事件聚合 [JWT] |
| GET | `/api/monitor/attack` | 攻击态势 [JWT] |
| GET | `/api/monitor/events` | 监控事件 [JWT] |
| GET | `/api/monitor/snapshots` | 监控快照 [JWT] |
| POST | `/api/monitor/handle` | 登记处置动作（双写审计与活动日志） [JWT] |
| GET | `/api/etcd/storage` | etcd 存储用量（直连 2381 metrics） [JWT] |

### AIOps 智能运维（19）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/aiops/analysis` | AIOps 分析总览 [JWT] |
| GET | `/api/aiops/health` | AIOps 引擎健康 [JWT] |
| GET | `/api/aiops/rca` | 根因定位（代理） [JWT] |
| GET | `/api/aiops/baseline` | 动态基线（代理） [JWT] |
| GET | `/api/aiops/runbook` | 自愈剧本列表（代理） [JWT] |
| POST | `/api/aiops/runbook/execute` | 执行剧本（代理） [JWT] |
| GET | `/api/aiops/chat` | ChatOps 对话（代理） [JWT] |
| GET | `/api/aiops/chat/models` | 可用模型列表（代理） [JWT] |
| GET | `/api/aiops/chat/config` | 查看脱敏大模型配置（代理） [JWT] |
| POST | `/api/aiops/chat/config` | 更新大模型配置（代理，持久化到引擎侧 Secret） [JWT] |
| GET | `/api/aiops/timeline` | 告警时间线 [JWT] |
| GET | `/api/aiops/alerts` | 降噪后告警 [JWT] |
| GET | `/api/aiops/rootcause` | 平台侧根因分析 [JWT] |
| GET | `/api/aiops/forecast` | 容量/负载预测 [JWT] |
| GET | `/api/aiops/playbooks` | 平台侧剧本库 [JWT] |
| POST | `/api/aiops/playbooks/:id/run` | 触发剧本 [JWT] |
| GET | `/api/aiops/knowledge` | 运维知识库 [JWT] |
| POST | `/api/aiops/knowledge` | 写入知识库 [JWT] |
| POST | `/api/aiops/ask` | 智能问答 [JWT] |

### ELK 日志中心（5）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/elk/health` | Elasticsearch 健康 [JWT] |
| GET | `/api/elk/indices` | 索引列表 [JWT] |
| GET | `/api/elk/namespaces` | 日志中的命名空间 [JWT] |
| GET | `/api/elk/pods` | 日志中的 Pod [JWT] |
| GET | `/api/elk/search` | 日志关键字检索 [JWT] |

### CI/CD 流水线（6）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/cicd/health` | Jenkins 健康 [JWT] |
| GET | `/api/cicd/jobs` | 任务列表 [JWT] |
| GET | `/api/cicd/job/:name/builds` | 构建历史 [JWT] |
| GET | `/api/cicd/job/:name/build/:num/stages` | 构建阶段 [JWT] |
| GET | `/api/cicd/job/:name/build/:num/log` | 构建日志 [JWT] |
| POST | `/api/cicd/job/:name/build` | 触发构建（写审计） [JWT] |

### 升级与备份（8）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/upgrade/plan` | 集群升级方案 [JWT] |
| GET | `/api/upgrade/assessment` | 升级前评估 [JWT] |
| GET | `/api/upgrade/export` | 导出升级方案 [JWT] |
| POST | `/api/backup/run` | 执行组件备份 [JWT] |
| GET | `/api/backup/list` | 备份记录 [JWT] |
| GET | `/api/backup/retention` | 备份保留策略 [JWT] |
| POST | `/api/backup/retention` | 更新保留策略 [JWT] |
| POST | `/api/backup/cleanup` | 清理过期备份 [JWT] |

### 服务拓扑（5）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/topology` | 服务拓扑（含节点状态、健康评分、问题清单） [JWT] |
| GET | `/api/topology/preview` | 删除影响分析 [JWT] |
| POST | `/api/topology/delete` | 级联删除 [JWT] |
| GET | `/api/topology/detail` | 单对象运维详情（概要/规格/事件/关联/YAML） [JWT] |
| GET | `/api/topology/watch` | WebSocket 实时拓扑推送（Informer 增量事件） [JWT（?token=）] |

### Helm 应用与备份（19）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/helm/releases` | Release 列表 [JWT] |
| GET | `/api/helm/releases/:namespace/:name/overview` | Release 全景详情 [JWT] |
| GET | `/api/helm/releases/:namespace/:name/history` | Release 历史 [JWT] |
| GET | `/api/helm/releases/:namespace/:name/values` | Release Values [JWT] |
| GET | `/api/helm/releases/:namespace/:name/manifest` | Release Manifest [JWT] |
| POST | `/api/helm/releases/:namespace/:name/rollback` | 回滚 Release [JWT] |
| POST | `/api/helm/releases/:namespace/:name/uninstall` | 卸载 Release [JWT] |
| GET | `/api/helm/charts` | 本地 Chart 仓库 [JWT] |
| GET | `/api/helm/valuesfile` | 查看 Chart values 文件 [JWT] |
| POST | `/api/helm/valuesfile` | 保存 Chart values 文件 [JWT] |
| POST | `/api/helm/sync` | 同步单个 Release [JWT] |
| POST | `/api/helm/sync-all` | 同步全部 Release [JWT] |
| POST | `/api/helm/releases/:namespace/:name/backup` | 创建单 Release 全关联快照 [JWT] |
| POST | `/api/helm/backup-all` | 全量备份所有 Release [JWT] |
| GET | `/api/helm/backups` | 备份快照列表 [JWT] |
| GET | `/api/helm/backups/file` | 查看快照内单个文件 [JWT] |
| GET | `/api/helm/backups/download` | 下载整包快照 [JWT] |
| DELETE | `/api/helm/backups` | 删除快照 [JWT] |
| GET | `/api/helm/backup-status` | 备份任务状态 [JWT] |

---

## 3. 相关文档

- [系统架构](ARCHITECTURE.md)
- [配置说明](CONFIGURATION.md)
- [部署手册](DEPLOYMENT.md)
