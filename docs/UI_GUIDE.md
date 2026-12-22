# 界面功能说明

> 所有截图均由开源版前端使用**文档保留地址（`192.0.2.x` / `10.8.0.x`）示例数据**渲染生成，不含真实主机、账号、口令或生产日志。界面风格为 Element Plus 原生后台风格，桌面端优先，兼顾常见笔记本分辨率。

---

## 1. 登录页

![登录页](screenshots/01-login.png)

| 项 | 说明 |
|---|---|
| 登录方式 | 用户名 + 密码，提交至 `POST /api/login` 获取 8 小时 JWT |
| 初始账号 | 由 `ADMIN_USER` 指定（默认 `admin`） |
| 初始密码 | 由 `ADMIN_PASSWORD` 指定；未设置时首次启动随机生成并打印在启动日志 |
| 登录后 | 令牌存于 `localStorage.k8m_token`，按角色跳转工作台 |

---

## 2. Dashboard 概览

![Dashboard](screenshots/02-dashboard.png)

| 模块 | 内容 |
|---|---|
| 顶部指标卡 | 节点数（Ready 数）、Pod 总数（Running 数）、命名空间数、集群容量 |
| 资源环形图 | 内存使用率、CPU 使用率（ECharts；有 metrics-server 时显示真实用量，否则显示请求估算） |
| 节点资源表 | 节点角色、IP、Pod 数、CPU/内存/磁盘进度条、kubelet 版本 |
| 自动刷新 | 右上角开关控制定时拉取，支持手动「刷新」 |

---

## 3. 节点管理

![节点管理](screenshots/03-nodes.png)

- 节点状态、角色、内部 IP、资源用量与运行时长。
- 支持 **cordon / uncordon** 调度控制。
- 支持为节点设置「忽略告警」，后台协程在节点恢复 Ready 后自动解除静默。
- 集成宿主机虚拟机电源状态（需配置 `VM_AGENT_URL` / `VM_AGENT_TOKEN`）。

---

## 4. 通用资源页（Deployment / Pod / Service 等）

![资源页](screenshots/09-resource.png)

- 通过 `router.js` 的 `meta.kind` 复用同一页面，覆盖 20+ 类资源。
- 支持命名空间筛选、关键字搜索、YAML 详情查看。
- 工作负载支持 **扩缩容、滚动重启、Pod 日志、实时监控**。
- `Secret` 仅展示名称、类型与数据条目数，**不展示密钥值**。

---

## 5. 服务拓扑与关联分析

![服务拓扑](screenshots/04-topology.png)

| 能力 | 说明 |
|---|---|
| 分层布局 | 入口 → 服务 → 工作负载 → Pod → 节点 → 配置/证书 → 存储 → StorageClass |
| 健康着色 | 绿（健康）/ 黄（告警）/ 红（严重）/ 灰（未知），顶部汇总统计 |
| 关系图例 | 创建/管理、Service 路由、Ingress 后端、TLS 证书引用、挂载配置、环境引用、持久存储、调度到节点、存储供应 |
| 交互 | 缩放与适应宽度、按名称/类型/关系筛选、仅显示异常、点节点弹出运维详情 |
| 实时推送 | Informer + WebSocket 增量更新，断线自动降级轮询 |
| 删除影响 | 删除前预览受影响对象（`/api/topology/preview`） |

---

## 6. 网络拓扑

![网络拓扑](screenshots/05-network-topology.png)

- 展示 LAN / VIP / VPN 隧道 / 公网链路与节点可达性探测结果。
- 聚合 K8s 节点信息、blackbox 探测与静态拓扑模型，只读无写操作。
- 示例数据全部使用文档保留地址，可按实际网络结构修改前端模型或后端聚合逻辑。

---

## 7. 监控中心

![监控中心](screenshots/06-monitoring.png)

| 页签 | 功能 |
|---|---|
| 告警中心 | 告警规则与活跃告警、级别筛选 |
| 节点指标 | node-exporter 指标与使用率 |
| 异常流量 / 攻击态势 | 流量与 SSH 攻击聚合分析 |
| 操作留痕 | 处置动作登记（双写审计与活动日志） |
| etcd 存储 | 直连各 master `2381/metrics`，不强依赖 Prometheus |
| 采集目标 / 模板库 | Target 健康、监控模板导入导出与自定义模板管理 |

---

## 8. Helm 应用管理

![Helm 应用](screenshots/07-helm.png)

- Release 列表含 Chart 版本、App 版本、Revision、状态与部署时间。
- **全景详情**：关联资源、Pod 明细、告警事件、NOTES、Values、Manifest、历史版本。
- 支持回滚、卸载、本地 Chart values 编辑、单个/全量同步。
- **备份中心**：单 Release 或全量快照（元信息、Values、Manifest、NOTES、历史、关联资源与告警事件、本地 Chart values 源文件）+ sha256 清单，支持在线查看、下载与删除。

---

## 9. AIOps 智能运维

![AIOps](screenshots/08-aiops.png)

- 代理集群内 AIOps 引擎：根因定位、动态基线、自愈剧本、ChatOps 与模型配置。
- 平台侧增强：告警时间线、降噪、预测、剧本库、知识库与智能问答。
- 大模型配置页仅展示脱敏信息，更新 Key 时持久化到引擎侧 Secret，不返回明文。

---

## 10. 其余功能页面速查

| 菜单 | 页面 | 主要内容 |
|---|---|---|
| 平台管理 | 平台总览 / 用户与角色 / 审计日志 / 证书管理 / 平台设置 | 用户 CRUD、角色分配、审计查询、TLS 证书临期、集成状态 |
| 云原生融合中心 | 能力全景 / 六层容灾 / 边缘站点 / 数据服务 / 租户配额 | 配置驱动，明确区分「实测」与「规划」 |
| 安全与治理 | NetworkPolicy / HPA / PDB / Quota / LimitRange / PriorityClass / 证书 | 治理类资源与 SSH 安全防御中心 |
| 镜像与交付 | 镜像仓库 / Harbor 仓库 / CI/CD 流水线 / Helm 应用 | 镜像统计、分发命令生成、Jenkins 构建与 Helm 管理 |
| 运维与观测 | 事件中心 / 巡检报告 / 升级助手 / 服务拓扑 / 网络拓扑 / 日志中心 / 监控中心 / AIOps | 日常观测与运维闭环 |
| 系统管理 | 创建服务 / Web 终端 / 系统信息 | 4 步创建向导、kubectl 命令生成、版本与组件信息 |

---

## 11. 菜单与权限说明

- 侧边栏由 `frontend/src/router.js` 的路由 `meta` 自动生成，新增页面只需在 `router.js` 注册一次。
- `adminOnly: true` 的页面（用户与角色、平台设置）仅管理员可见，后端 `requireAdmin` 二次校验。
- `viewer` 角色登录后可查看数据但所有写按钮不可用；`operator` 可执行日常运维但不能管理用户。

---

## 12. 截图复现方式

若需基于自己的环境重新生成界面截图：

1. 配置 `KUBECONFIG` 与所需环境变量；
2. `bash start.sh` 启动平台并登录；
3. 使用浏览器开发者工具或自动化工具按上述路由逐一截图；
4. 发布前请对截图中的真实 IP、域名、用户名与日志内容做脱敏处理。
