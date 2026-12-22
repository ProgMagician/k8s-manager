# 系统架构设计

> 本文说明 K8s Manager 的分层结构、请求链路、关键设计决策与扩展方式。示例地址均为 RFC 5737 文档保留地址。

---

## 1. 架构总览

K8s Manager 采用**「前后端分离开发、单进程单端口交付」**的紧凑架构：

- **开发期**：Vue 3 + Vite 运行在 5173，通过 proxy 把 `/api` 转发到 Go 后端（默认 18080）。
- **交付期**：`npm run build` 的产物复制到 `backend/static/`，Go 进程通过 `STATIC_DIR` 提供静态文件并对非 `/api/` 路径做 SPA 回退；对外只暴露一个 HTTP 端口。
- **数据面**：不依赖任何外部数据库。集群数据来自 Kubernetes apiserver 与 metrics-server；运维留痕（用户表、审计、监控活动、安全活动、巡检快照）以 JSON/JSONL 文件落盘，路径由环境变量指定。

```mermaid
flowchart TB
    subgraph Client["客户端层"]
        B["浏览器 Vue 3 SPA"]
    end

    subgraph Process["Go 单进程（Gin）"]
        direction TB
        S1["静态托管 + SPA 回退"]
        S2["CORS 中间件"]
        S3["JWT 鉴权中间件"]
        S4["RBAC 角色中间件"]
        S5["审计中间件（只记元数据）"]
        S6["路由分派 /api/*"]
        S7["K8s 客户端单例"]
        S8["外部系统代理与配置读取"]
        S9["后台协程：Informer / 告警忽略监听"]
        S1 --> S2 --> S3 --> S4 --> S5 --> S6
        S6 --> S7
        S6 --> S8
        S9 -.->|"WebSocket 推送"| B
    end

    subgraph Cluster["Kubernetes 集群"]
        API["apiserver"]
        MET["metrics-server / node-exporter"]
        ETCD["etcd :2381/metrics"]
    end

    subgraph Tooling["可选外部工具链（代理层）"]
        PROM["Prometheus / Alertmanager / Grafana"]
        ES["Elasticsearch"]
        JEN["Jenkins"]
        HAR["Harbor"]
        AIO["AIOps 引擎"]
        HELM["Helm CLI / Chart 目录"]
        VMA["宿主机电源代理"]
    end

    B -->|"静态资源"| S1
    B -->|"HTTP /api/* · WS"| S2
    S7 --> API
    S7 --> MET
    S8 --> PROM
    S8 --> ES
    S8 --> JEN
    S8 --> HAR
    S8 --> AIO
    S8 --> HELM
    S8 --> VMA
    S8 --> ETCD
```

---

## 2. 分层职责与代码映射

| 层 | 目录/文件 | 职责 | 关键机制 |
|---|---|---|---|
| 入口与装配 | `backend/main.go` | 校验 K8s 连接、启动后台协程、装配中间件与 135 个路由、静态托管 | `getClients()` 启动时探测 apiserver 与 metrics-server；`ServerVersion()` 判空容错，apiserver 抖动不影响启动 |
| 认证与用户 | `auth.go`、`rbac_users.go` | JWT 签发/解析、bcrypt 哈希、用户文件持久化、角色权限 | `init()` 按文件名字母序先于 `rbac_users.go`；缺省口令由 `crypto/rand` 生成 |
| 平台治理 | `platform.go`、`audit.go` | 平台总览、用户/角色/审计/证书/设置 | TLS Secret 按 `x509` 解析有效期；审计只写方法/路径/操作者/结果，不写请求体 |
| K8s 客户端 | `k8s.go`、`registry.go` | 客户端单例、metrics 探测、16+ 类资源元数据注册表 | 优先 `KUBECONFIG`，集群内自动 `rest.InClusterConfig()` |
| 通用资源 | `resources.go`、`overview.go` | 资源列表/YAML/创建/删除/扩缩容/滚动重启/日志/节点调度 | 动态客户端 `dynamic.Interface` 统一一套代码管理多类资源；节点列表取消 N+1 查询，单次全量分组 |
| 服务拓扑 | `topology.go`、`topology_detail.go`、`topology_ops.go`、`topology_health.go`、`topology_watch.go` | 关联图构建、健康着色、单对象详情、删除影响分析、增量推送 | Informer 监听变更 → 通道 → WebSocket 广播；断线由前端降级轮询 |
| 监控与巡检 | `monitoring.go`、`pod_monitor.go`、`report.go`、`etcd_monitor.go`、`monitor_templates.go` | Prometheus 查询、告警、节点指标、模板导入、巡检报告、etcd 存储直采 | 直连各 master `2381/metrics`，不强依赖 Prometheus |
| 日志与检索 | `elk_proxy.go` | 代理 Elasticsearch 索引、命名空间、Pod 检索 | 环境变量配置地址与索引模式 |
| 应用与发布 | `helm_manage.go`、`helm_backup.go`、`cicd.go`、`harbor_proxy.go`、`image_registry.go` | Helm Release 全景与全量备份、Jenkins 构建、Harbor 统计、镜像分发命令 | 调用本地 `helm` CLI；备份快照含 sha256 清单 |
| 智能与安全 | `aiops_*.go`、`security.go`、`net_topology.go`、`fusion.go` | AIOps 代理/增强、SSH 攻击审计、网络探测、融合能力聚合 | 写接口仅登记留痕，**不执行系统级变更** |
| 基础设施联动 | `upgrade.go`、`vm_power.go`、`node_ops.go` | 升级评估、组件备份、宿主机电源代理、SSH 节点操作 | 通过环境变量控制目标地址与令牌 |

---

## 3. 关键数据流

### 3.1 认证与鉴权链路

```mermaid
sequenceDiagram
    participant U as 浏览器
    participant G as Gin 中间件链
    participant UDB as users.json（bcrypt）
    participant API as 业务处理器

    U->>G: POST /api/login {username, password}
    G->>UDB: checkPassword(hash, password)
    UDB-->>G: 通过
    G-->>U: JWT（含 username/role/displayName，8h）
    U->>G: GET /api/xxx（Authorization: Bearer <JWT>）
    G->>G: parseIdentity 校验签名与过期
    G->>UDB: 实时查询用户是否存在且启用
    G->>G: RBACMiddleware 校验角色
    G->>G: AuditMiddleware 记录写操作元数据
    G->>API: 进入业务处理
    API-->>U: JSON 响应
```

要点：

1. **实时用户校验**：新令牌每次请求都回查用户表，用户被删除或停用后令牌立即失效，无需等 8 小时过期。
2. **旧令牌兼容**：升级前不含 role 字段的旧令牌按 Legacy 分支处理，直到自然过期。
3. **WebSocket 特例**：浏览器无法给 WebSocket 设置 `Authorization` 头，因此 `/api/topology/watch` 单独鉴权并支持 `?token=` 传参。
4. **RBAC 三级**：`viewer` 只读、`operator` 可写但不管理用户、`admin` 全部；前端 `router.js` 用 `adminOnly` 做路由守卫，后端 `requireAdmin` 做二次拦截。

### 3.2 通用资源操作链路

```mermaid
flowchart LR
    A["Vue ResourcePage.vue"] -->|"GET /api/resources/:kind"| B["listResources"]
    B --> C["registry.go 校验 kind 与命名空间"]
    C --> D["dynamic client List"]
    D --> E["按状态/年龄/指标组装"]
    E --> F["JSON 响应"]
    A -->|"POST /api/resources/:kind/:ns/:name/scale"| G["scaleResource"]
    G --> H["RBAC 校验 + 审计"]
    H --> I["Patch replicas / 滚动重启注解"]
    I --> J["apiserver"]
```

### 3.3 服务拓扑与实时推送

```mermaid
flowchart LR
    subgraph Backend
        INF["Informer 监听<br/>Deployment/Service/Pod/Ingress/Node..."]
        CH["增量事件通道"]
        BUILDER["拓扑构建器<br/>关联边 + 健康评分"]
        WS["WebSocket 广播"]
    end
    INF --> CH --> BUILDER --> WS
    WS -->|"增量推送"| FE["Vue 拓扑画布 ECharts"]
    FE -->|"断线降级"| POLL["定时轮询 /api/topology"]
```

健康评分综合节点 Ready、Pod 状态、重启次数、证书临期、告警事件等因素，输出绿/黄/红/灰四色；单对象详情通过 `/api/topology/detail` 按需拉取，避免首屏加载全部 YAML。

### 3.4 外部系统代理链路

所有外部集成集中在后端，避免浏览器跨域与凭据暴露：

| 外部系统 | 后端入口 | 凭据来源 | 失败策略 |
|---|---|---|---|
| Prometheus / Alertmanager / Grafana | `monitoring.go` | `PROMETHEUS_URL` / `ALERTMANAGER_URL` / `GRAFANA_URL` | 返回降级提示与空数据，不影响 K8s 模块 |
| Elasticsearch | `elk_proxy.go` | `ELASTICSEARCH_URL` / `ES_INDEX_PATTERN` | 健康检查失败时页面提示未配置 |
| Jenkins | `cicd.go` | `JENKINS_URL` | 触发构建写审计；失败返回上游错误 |
| Harbor | `harbor_proxy.go` | `HARBOR_URL` / `HARBOR_USER` / `HARBOR_PASSWORD` | Basic Auth 由后端注入，不返回前端 |
| AIOps 引擎 | `aiops_proxy.go` | `AIOPS_URL` | 统一代理并透传超时控制（10~120s） |
| Helm CLI | `helm_manage.go` / `helm_backup.go` | `HELM_BIN` / `HELM_BACKUP_DIR` | 本地命令执行，输出解析为 JSON |

---

## 4. 前端架构

```text
frontend/src/
├── main.js            # 应用入口、Element Plus 注册
├── App.vue            # 根组件
├── router.js          # 40+ 路由、菜单 meta、登录守卫、adminOnly 守卫
├── api.js             # Axios 实例、JWT 头注入、统一错误处理
├── store.js           # Pinia 全局状态（用户/角色/主题/侧边栏）
├── styles.css         # 全局样式与后台风格变量
├── theme.js           # 主题切换
└── views/             # 按功能拆分的页面组件（懒加载）
```

- **路由懒加载**：所有页面通过 `() => import('./views/xxx.vue')` 按需加载，首屏包体小。
- **统一资源页**：`ResourcePage.vue` 通过 `meta.kind` 复用一套页面覆盖 20+ 种资源。
- **菜单与路由同源**：侧边栏由 `router.js` 的 `meta.title` / `meta.icon` 生成，增删页面只需改一处。

---

## 5. 关键设计决策

| 决策 | 理由 | 代价 / 应对 |
|---|---|---|
| 不引入数据库 | 降低部署门槛，避免额外的备份与权限管理；运维数据本就以 K8s 为唯一事实源 | 用户/审计/活动记录用文件落盘，通过环境变量指定持久化目录；多副本部署需共享卷 |
| 动态客户端统一 CRUD | 16+ 类资源的操作逻辑高度一致，避免重复代码 | 特殊资源（如扩缩容、日志、Pod 监控）单独实现处理器 |
| 单进程托管静态资源 | 一条命令启动，适合离线/内网环境 | 前端更新需重新构建并复制到 `static/`；`start.sh` 已自动处理 |
| 缺省凭据随机生成 | 开源仓库绝不内置默认口令，避免「开箱即裸奔」 | 重启后随机 JWT 密钥失效；生产应显式配置 `JWT_SECRET` |
| 安全/融合写操作只登记 | 避免 Web 面板成为宿主机提权入口，满足变更可追溯 | 真正的加固动作需运维人员按预案在受控会话中执行 |
| 预留环境变量全覆盖 | 同一份二进制可适配不同集群与工具链 | 变量较多（34 个），见 [CONFIGURATION.md](CONFIGURATION.md) |

---

## 6. 性能与容错

- **启动容错**：`ServerVersion()` 返回 nil 时不 panic，版本显示 `unknown`，服务照常启动。
- **N+1 查询消除**：节点列表一次拉取全量 Pod 后按节点分组，避免逐节点查询。
- **磁盘用量缓存**：30 秒缓存，降低 apiserver 压力。
- **指标探测降级**：metrics-server 不可用时节点 CPU/内存显示 `-`，不影响资源列表。
- **WebSocket 降级**：Informer 推送断开时前端自动回退到定时轮询。
- **原子发布**：配合外部 CI/CD 使用「版本目录 + `current` 软链切换 + 健康检查失败回滚」（见 [DEPLOYMENT.md](DEPLOYMENT.md)）。

---

## 7. 扩展指南

### 新增一类 K8s 资源

1. 在 `backend/registry.go` 中注册资源元数据（Kind、API Group/Version、复数名、是否命名空间级）。
2. 若需要专属视图，在 `frontend/src/router.js` 添加 `resourceRoute('xxx', '标题', '图标')`。
3. 通用列表/YAML/创建/删除能力自动复用；如需扩缩容或重启，在 `resources.go` 增加对应分支。

### 新增外部系统代理

1. 在 `backend/` 新建 `xxx_proxy.go`，从环境变量读取地址与凭据。
2. 在 `backend/main.go` 的 `api` 组注册路由（自动继承 JWT + RBAC + 审计）。
3. 在 `docs/CONFIGURATION.md` 补充环境变量，在 `frontend/src/views/` 增加页面。
4. 约定：上游不可用时返回明确降级信息，不暴露上游凭据，不阻塞核心 K8s 功能。

### 增加角色或权限粒度

在 `rbac_users.go` 的 `validRole` 与 `RBACMiddleware` 中扩展角色定义，并在 `router.js` 的 `meta` 中声明访问条件。

---

## 8. 相关文档

- [部署手册](DEPLOYMENT.md)
- [API 清单](API.md)
- [配置全表](CONFIGURATION.md)
- [安全模型](SECURITY.md)
