# K8s Manager —  Kubernetes 集群管理平台

> 一个基于 **Go (Gin) + Vue 3** 的轻量级 Kubernetes 集群管理平台：前后端分离开发、**单进程单端口部署**，通过 kubeconfig 或集群内 ServiceAccount 连接集群，覆盖工作负载、服务网络、存储、监控、日志、Helm、CI/CD、镜像仓库、AIOps 与集群治理等场景。

[![Go](https://img.shields.io/badge/Go-1.22+-00ADD8?logo=go)](https://go.dev/)
[![Vue](https://img.shields.io/badge/Vue-3.5-4FC08D?logo=vuedotjs)](https://vuejs.org/)
[![License](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)

---

## 目录

- [为什么做这个项目](#为什么做这个项目)
- [核心特性](#核心特性)
- [界面预览](#界面预览)
- [系统架构](#系统架构)
- [技术栈](#技术栈)
- [快速开始](#快速开始)
- [配置说明](#配置说明)
- [项目结构](#项目结构)
- [文档索引](#文档索引)
- [安全设计](#安全设计)
- [路线图](#路线图)
- [许可](#许可)

---

## 为什么做这个项目

市面上的 Kubernetes 管理面板功能强大，但往往存在三类痛点：

| 痛点 | 本项目的应对 |
|---|---|
| 部署链路重，需要独立数据库、消息队列、多个微服务 | **零外部依赖**：Go 单进程托管前端构建产物，kubeconfig 直连 apiserver，不需要数据库 |
| 开源面板与私有运维体系（Harbor / Jenkins / Prometheus / ELK / AIOps）割裂 | **可插拔代理层**：统一在后端做 API 聚合与鉴权，对接外部系统全靠环境变量开关 |
| 界面只展示资源，缺少「巡检 / 拓扑 / 容灾 / 审计 / 备份」等真实运维动作 | **面向 SRE 的工作台**：服务拓扑、删除影响分析、一键巡检、Helm 全量备份、审计留痕 |

**定位**：不是要替代 Rancher / KubeSphere，而是提供一个**容易读懂、容易改造、容易单机部署**的运维工作台，适合中小集群、实验室集群、Homelab 与教学实训环境。

> 说明：本仓库为**脱敏开源版**。所有示例 IP 均使用 RFC 5737 文档保留地址（`192.0.2.0/24`、`198.51.100.0/24`、`203.0.113.0/24`），所有配置文件中的示例数据均为占位演示，不含任何真实主机、账号、口令或密钥。

---

## 核心特性

### 1. 集群资源管理（16+ 类 Kubernetes 资源，统一动态客户端）

| 分类 | 资源与能力 |
|---|---|
| 工作负载 | Deployment / StatefulSet / DaemonSet / ReplicaSet / Pod / Job / CronJob：列表、YAML 详情、扩缩容、滚动重启、Pod 日志、实时监控 |
| 服务与网络 | Service / Ingress / NetworkPolicy / HPA / PDB / ResourceQuota / LimitRange / PriorityClass |
| 配置与存储 | ConfigMap / Secret（**只列键名与类型，不展示密钥值**）/ Namespace / PV / PVC / StorageClass |
| 集群运维 | 节点状态与资源用量、cordon / uncordon、节点告警忽略与恢复自动解除、事件中心、证书临期检查 |
| 创建向导 | 4 步表单（基本信息 → 容器配置 → 服务设置 → 确认）生成 YAML 并提交，内置 Nginx / Redis / BusyBox 模板 |

### 2. 可视化与实时拓扑

- **服务拓扑工作台**：聚合 Deployment / StatefulSet / Pod / Service / Ingress / Node / ConfigMap / Secret / PVC / StorageClass / TLS 证书，按健康状态着色（绿/黄/红/灰）。
- **点选运维详情**：单对象概要、规格、容器 requests/limits、镜像 tag、重启次数、运行时长、状态条件、关联事件与原始 YAML。
- **Informer + WebSocket 实时推送**：集群变更增量推送，断线自动降级轮询。
- **删除影响分析**：级联删除前预览受影响对象。
- **网络拓扑**：节点与链路（LAN / VIP / WireGuard / 公网）可视化与可达性探测。

### 3. SRE 工作台（运维闭环）

| 模块 | 说明 |
|---|---|
| 监控中心 | Prometheus 指标与告警、node-exporter 节点指标、Target 健康、Grafana 看板快捷入口、监控模板导入导出、流量/攻击/事件与处置登记 |
| 日志中心 | 代理 Elasticsearch，支持命名空间/Pod 过滤与关键字检索 |
| 一键巡检 | 汇总集群健康数据，生成巡检报告并支持导出 |
| 集群升级助手 | 版本评估、升级方案导出、版本知识库、etcd 快照与证书/配置备份登记 |
| Helm 应用管理 | Release 全景详情（关联资源、Pod、事件、NOTES、Chart/App 版本、历史）、回滚/卸载、本地 Chart values 编辑、同步、**全量备份中心（含 sha256 清单）** |
| CI/CD 流水线 | 代理 Jenkins：任务列表、构建历史、阶段视图、构建日志、触发构建（写审计） |
| Harbor / 镜像仓库 | 项目、仓库、Tag 统计与健康检查；本地构建 + containerd 导入分发命令生成 |
| AIOps 智能运维 | 根因定位、动态基线、告警降噪、预测、自愈剧本、知识库、ChatOps（代理集群内引擎，可配置大模型） |
| SSH 安全防御 | 采集器日志解析、失败/成功分类、攻击时段分布、来源画像、加固预案与留痕（**只登记，不自动执行系统变更**） |
| 云原生融合中心 | 能力全景、六层容灾、边缘站点、数据服务、租户配额（配置驱动，区分「实测」与「规划」） |

### 4. 平台治理

- **JWT 鉴权**：8 小时有效期、bcrypt 密码哈希、令牌中携带角色并用实时用户表校验（停用后立即失效）。
- **三级 RBAC**：`viewer`（只读）/ `operator`（运维操作，不含用户管理）/ `admin`（全部权限），前端路由守卫 + 后端中间件双保险。
- **审计日志**：记录成功写操作与登录行为，**不记录请求体**，避免把口令、Secret、Token 写入日志。
- **用户管理**：创建/修改/停用/删除用户、重置密码、角色分配。

---

## 界面预览

> 以下截图由开源版前端使用**文档保留地址示例数据**渲染生成，不含任何真实环境信息。

| 界面 | 预览 | 说明 |
|---|---|---|
| 登录页 | ![登录页](docs/screenshots/01-login.png) | JWT 登录入口，支持角色化落地 |
| Dashboard 概览 | ![Dashboard](docs/screenshots/02-dashboard.png) | 集群资源总览、CPU/内存环形图、节点资源分布 |
| 节点管理 | ![节点管理](docs/screenshots/03-nodes.png) | 节点状态、资源用量、调度控制与告警忽略 |
| 服务拓扑 | ![服务拓扑](docs/screenshots/04-topology.png) | 资源关联图、健康着色、点选详情与删除影响分析 |
| 网络拓扑 | ![网络拓扑](docs/screenshots/05-network-topology.png) | LAN / VIP / VPN / 公网链路与探测状态 |
| 监控中心 | ![监控中心](docs/screenshots/06-monitoring.png) | 告警、节点指标、Target 状态与处置留痕 |
| Helm 应用管理 | ![Helm 应用](docs/screenshots/07-helm.png) | Release 全景详情与全量备份中心 |
| AIOps 智能运维 | ![AIOps](docs/screenshots/08-aiops.png) | 根因、基线、预测、剧本与知识库；截图为引擎未接入时的降级状态，接入后显示健康评分与告警聚合面板 |

完整界面功能说明见 [docs/UI_GUIDE.md](docs/UI_GUIDE.md)。

---

## 系统架构

```mermaid
flowchart LR
    subgraph Browser["浏览器"]
        UI["Vue 3 SPA<br/>Element Plus + ECharts"]
    end

    subgraph Backend["Go 单进程服务（Gin）"]
        MW["中间件链<br/>CORS → JWT → RBAC → Audit"]
        API["API 路由层<br/>135 个端点"]
        K8S["K8s Client 层<br/>client-go / dynamic client / metrics"]
        INF["后台协程<br/>Informer Watcher · 告警忽略监听"]
        PROXY["外部系统代理层<br/>Prometheus / ES / Jenkins / Harbor / AIOps"]
        STATIC["静态资源托管<br/>SPA 回退"]
    end

    subgraph External["被纳管系统（均可按环境变量选配）"]
        APISERVER["Kubernetes apiserver"]
        METRICS["metrics-server"]
        PROM["Prometheus / Alertmanager / Grafana"]
        ELK["Elasticsearch"]
        JENKINS["Jenkins"]
        HARBOR["Harbor"]
        AIOPS["AIOps 引擎"]
        HELM["Helm CLI"]
    end

    UI -->|"HTTP /api/* · WebSocket"| MW
    UI -->|"静态页面"| STATIC
    MW --> API
    API --> K8S
    API --> PROXY
    API --> INF
    K8S --> APISERVER
    K8S --> METRICS
    PROXY --> PROM
    PROXY --> ELK
    PROXY --> JENKINS
    PROXY --> HARBOR
    PROXY --> AIOPS
    API --> HELM
    INF -.->|"增量事件推送"| UI
```

### 分层说明

| 层 | 职责 | 关键实现 |
|---|---|---|
| 接入层 | 静态资源、SPA 回退、CORS、健康检查 | `backend/main.go` |
| 安全层 | JWT 签发/校验、角色鉴权、审计留痕 | `auth.go`、`rbac_users.go`、`platform.go` |
| 资源层 | 统一的 16+ 类 K8s 资源 CRUD 与扩缩容/重启/日志 | `k8s.go`、`registry.go`、`resources.go`、`overview.go` |
| 拓扑层 | 资源关联构建、健康评分、详情、影响分析、Informer 推送 | `topology*.go`、`topology_watch.go` |
| 能力层 | 监控、日志、CI/CD、Helm、Harbor、AIOps、安全、融合中心 | `monitoring.go`、`cicd.go`、`helm_*.go`、`aiops_*.go`、`fusion.go`、`security.go` |
| 前端层 | 路由懒加载、统一请求封装、角色守卫、主题 | `frontend/src/router.js`、`api.js`、`store.js`、`views/` |

详细的数据流、设计决策与扩展方式见 [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)。

---

## 技术栈

| 层 | 选型 | 版本 |
|---|---|---|
| 后端语言 | Go | 1.22+ |
| Web 框架 | Gin + gin-contrib/cors | gin v1.10 |
| K8s 客户端 | client-go / dynamic client / metrics-client | v0.27 |
| 认证 | JWT (HS256) + bcrypt | golang-jwt/jwt v4、x/crypto |
| 前端框架 | Vue 3 + Vite | Vue 3.5 / Vite 6 |
| UI 组件 | Element Plus + Icons Vue | 2.9 |
| 图表 / 拓扑 | ECharts | 5.5 |
| 状态 / 路由 | Pinia + vue-router | 2.3 / 4.5 |
| HTTP 客户端 | Axios | 1.7 |

---

## 快速开始

### 前置条件

1. **Go 1.22+**（编译后端）
2. **Node.js 18+**（仅首次构建前端或开发模式需要）
3. **可访问的 Kubernetes 集群**与具备相应权限的 `kubeconfig`（或使用集群内 ServiceAccount）
4. 可选：metrics-server（启用节点/容器指标）、Prometheus / Elasticsearch / Jenkins / Harbor / Helm（按需开启对应模块）

### 方式一：一键启动（推荐）

```bash
git clone <YOUR_REPO_URL> k8s-manager
cd k8s-manager

# 1. 放置 kubeconfig（或从集群 master 复制）
mkdir -p backend/config
scp root@<K8S_MASTER_IP>:/etc/kubernetes/admin.conf backend/config/kubeconfig

# 2. 设置初始管理员凭据（不设置则自动生成随机密码并打印在启动日志）
export ADMIN_USER=admin
export ADMIN_PASSWORD='<YOUR_STRONG_PASSWORD>'
export JWT_SECRET='<YOUR_RANDOM_SECRET>'

# 3. 一键构建并启动（默认 8080 端口）
bash start.sh
```

浏览器打开 `http://localhost:<PORT>`。

> **安全提醒**：首次启动即会创建管理员用户文件（默认 `/opt/k8s-manager/users.json`，无写权限时自动退到系统临时目录）。请务必通过环境变量设置强密码与 JWT 密钥，不要把 kubeconfig 或用户文件提交到代码仓库。

### 方式二：开发模式（前后端分离热更新）

```bash
# 终端 1：后端（默认 18080）
cd backend
go build -o k8s-manager .
PORT=18080 ./k8s-manager

# 终端 2：前端（5173，vite.config.js 代理 /api 到 127.0.0.1:8080）
cd frontend
npm install
npm run dev
```

> 开发模式下如修改后端端口，请同步修改 `frontend/vite.config.js` 的 `server.proxy.target`。

### 方式三：集群内运行（ServiceAccount）

将平台自身部署到集群内时，不挂载 kubeconfig，后端自动使用 in-cluster 配置；需为 ServiceAccount 绑定足够权限的 ClusterRole（生产建议按最小权限裁剪）。示例清单见 [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md#方式三集群内部署)。

---

## 配置说明

平台**零配置文件强依赖**，全部通过环境变量驱动。核心变量：

| 变量 | 默认值 | 说明 |
|---|---|---|
| `PORT` | `8080` | HTTP 监听端口 |
| `KUBECONFIG` | `config/kubeconfig` | kubeconfig 路径；集群内自动使用 in-cluster 配置 |
| `STATIC_DIR` | `static` | 前端构建产物目录 |
| `ADMIN_USER` | `admin` | 首次初始化的管理员用户名 |
| `ADMIN_PASSWORD` | **随机生成** | 首次初始化的管理员密码；**未设置时随机生成并打印在启动日志** |
| `JWT_SECRET` | **随机生成** | JWT 签名密钥；未设置时每次启动随机生成（重启后旧令牌失效） |
| `K8M_USERS_FILE` | `/opt/k8s-manager/users.json` | 用户数据文件路径（无写权限时退到临时目录） |
| `PROMETHEUS_URL` | 示例地址 | Prometheus 地址 |
| `ELASTICSEARCH_URL` | 示例地址 | Elasticsearch 地址 |
| `JENKINS_URL` | 示例地址 | Jenkins 地址 |
| `HARBOR_URL` / `HARBOR_USER` / `HARBOR_PASSWORD` | 示例地址 / 空 | Harbor 地址与凭据（**建议运行时注入**） |
| `AIOPS_URL` | 示例地址 | 集群内 AIOps 引擎地址 |
| `VM_AGENT_URL` / `VM_AGENT_TOKEN` | 示例地址 / 空 | 宿主机电源代理地址与令牌 |
| `ETCD_METRICS_ENDPOINTS` | 示例地址 | etcd metrics 端点列表（逗号分隔） |

完整 34 个环境变量说明见 [docs/CONFIGURATION.md](docs/CONFIGURATION.md)。

---

## 项目结构

```text
k8s-manager/
├── backend/                       # Go 后端（16k+ 行）
│   ├── main.go                    # 入口、中间件链、135 个 API 路由、静态托管
│   ├── auth.go                    # JWT 签发校验、随机默认凭据
│   ├── rbac_users.go              # 用户存储、bcrypt、角色权限
│   ├── platform.go                # 平台总览、用户/角色/审计/证书/设置
│   ├── k8s.go / registry.go       # K8s 客户端、资源元数据
│   ├── resources.go / overview.go # 通用资源 CRUD、概览与节点
│   ├── topology*.go               # 服务拓扑、详情、影响分析、Informer 推送
│   ├── monitoring.go / pod_monitor.go / report.go / etcd_monitor.go
│   ├── helm_manage.go / helm_backup.go / cicd.go / harbor_proxy.go / image_registry.go
│   ├── aiops_*.go / elk_proxy.go / fusion.go / security.go / net_topology.go
│   ├── upgrade.go / vm_power.go / node_ops.go / audit.go
│   ├── config/                    # 配置驱动示例（fusion-config.json / security-config.json）
│   └── *_test.go                  # 单元测试
├── frontend/                      # Vue 3 前端
│   ├── src/router.js              # 路由与菜单定义（40+ 页面）
│   ├── src/api.js / store.js      # 请求封装与全局状态
│   ├── src/views/                 # 各功能页面组件
│   └── vite.config.js             # 开发代理与构建配置
├── docs/                          # 架构、部署、API、配置、界面、安全文档
│   └── screenshots/               # 界面截图（示例数据）
├── start.sh                       # 一键启动
├── deploy.sh                      # 推送到自有部署仓库
├── CHANGELOG.md                   # 功能演进记录
└── LICENSE
```

---

## 文档索引

| 文档 | 内容 |
|---|---|
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | 分层架构、数据流、认证鉴权、Informer 推送、外部集成、设计决策与扩展点 |
| [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) | 本地/生产/集群内三种部署方式、systemd、CI/CD、回滚、健康检查与排障 |
| [docs/API.md](docs/API.md) | 135 个 API 端点按模块分组清单与调用示例 |
| [docs/CONFIGURATION.md](docs/CONFIGURATION.md) | 34 个环境变量全表、示例配置文件说明、外部系统对接 |
| [docs/UI_GUIDE.md](docs/UI_GUIDE.md) | 界面截图与逐页功能/操作说明 |
| [docs/SECURITY.md](docs/SECURITY.md) | 安全模型、脱敏原则、生产加固清单与漏洞反馈 |
| [CHANGELOG.md](CHANGELOG.md) | 从基础资源平台到 SRE 工作台的完整演进记录 |

---

## 安全设计

- **不内置任何真实凭据**：仓库中不含 kubeconfig、用户数据文件、私钥、Token 或明文口令；示例 IP 全部为 RFC 5737 文档保留地址。
- **默认凭据安全化**：`ADMIN_PASSWORD` 与 `JWT_SECRET` 未设置时由 `crypto/rand` 生成随机值，前者仅打印在一次启动日志中。
- **最小暴露**：Secret 只展示键名/数量/类型，不返回密钥内容；审计只写请求元数据，不写请求体。
- **纵深防御**：JWT + 实时用户表校验 + 三级 RBAC + 前端路由守卫；WebSocket 单独鉴权（兼容 `?token=`）。
- **只读/登记边界**：SSH 安全防御、监控处置、融合演练等写接口**只登记动作与审计留痕，不直接修改宿主机系统配置**。

> 生产部署前请务必阅读 [docs/SECURITY.md](docs/SECURITY.md)，并限制平台访问来源（内网/VPN/反向代理认证）。

---

## 路线图

- [ ] 多集群 kubeconfig 上下文切换
- [ ] 交互式 Web Terminal（集成 ttyd 或 web-terminal）
- [ ] 资源配额趋势与容量预测
- [ ] GitOps 对接（ArgoCD / Flux）
- [ ] 更细粒度 RBAC（按命名空间授权）
- [ ] 国际化（i18n）与暗色主题

---

## 许可

MIT License，详见 [LICENSE](LICENSE)。

> 本项目用于学习与运维实践，请在取得对应集群授权后使用；对生产集群执行写操作前请做好备份与变更审批。
