# 配置说明

> 平台采用「环境变量优先、零强制配置文件」的设计。本文列出全部 34 个环境变量与两份配置驱动示例文件的用途。所有默认地址为 RFC 5737 文档保留地址，不含真实环境信息。

---

## 1. 核心服务变量

| 变量 | 默认值 | 是否敏感 | 说明 |
|---|---|---|---|
| `PORT` | `8080` | 否 | HTTP 监听端口，对外监听 `0.0.0.0:$PORT` |
| `STATIC_DIR` | `static` | 否 | 前端构建产物目录，需包含 `index.html` |
| `KUBECONFIG` | 未设置（回退 `config/kubeconfig`） | **是**（含集群凭证） | kubeconfig 路径；集群内自动使用 in-cluster ServiceAccount |
| `ADMIN_USER` | `admin` | 低 | 首次初始化管理员用户名 |
| `ADMIN_PASSWORD` | **随机生成** | **是** | 首次初始化管理员密码；未设置时 `crypto/rand` 生成 24 位十六进制并打印在启动日志 |
| `JWT_SECRET` | **随机生成** | **是** | JWT HS256 签名密钥；未设置时每次启动随机生成（重启后旧令牌失效） |
| `K8M_USERS_FILE` | `/opt/k8s-manager/users.json`（无写权限退到临时目录） | **是**（含 bcrypt 哈希） | 平台用户表持久化路径 |

---

## 2. 持久化与留痕变量

| 变量 | 默认值 | 说明 |
|---|---|---|
| `K8M_AUDIT_FILE` | `/opt/k8s-manager/audit.jsonl`（无写权限退到临时目录） | 审计日志路径（只写方法/路径/操作者/结果，不写请求体） |
| `K8M_FUSION_LOG` | 运行目录 `config/` 下的融合活动日志 | 融合中心演练/批量下发活动留痕 |
| `K8M_MONITOR_LOG` | 运行目录下的监控活动日志 | 监控中心处置动作留痕 |
| `MONITOR_SNAPSHOT_FILE` | 运行目录下的快照文件 | 监控快照落盘位置 |
| `K8M_SECURITY_CONFIG` | 运行目录 `config/security-config.json` | SSH 安全防御配置（预案与 IP 归属示例） |
| `K8M_SECURITY_DATA` | `/opt/k8s-manager/data/ssh-audit.json`（无写权限退到临时目录） | 采集器产出的 SSH 审计数据 |
| `K8M_SECURITY_LOG` | `/opt/k8s-manager/security-activities.jsonl` | 安全加固登记留痕 |
| `K8M_CUSTOM_TPL_DIR` | 运行目录下的自定义模板目录 | 用户导入的监控模板存储路径 |
| `NODE_MONITOR_DIR` | `/opt/node-monitor` | 节点监控采集目录 |

---

## 3. 外部系统对接变量

### 3.1 监控与日志

| 变量 | 默认值（示例） | 说明 |
|---|---|---|
| `PROMETHEUS_URL` | `http://10.96.0.10:9090` | Prometheus 查询地址 |
| `ALERTMANAGER_URL` | `http://10.96.0.11:9093` | Alertmanager 告警地址 |
| `GRAFANA_URL` | `http://10.96.0.12:80` | Grafana 看板跳转地址 |
| `AM_API` | 未设置 | 告警管理 API 覆盖地址 |
| `ELASTICSEARCH_URL` | `http://10.96.0.13:9200` | Elasticsearch 日志检索地址 |
| `ES_INDEX_PATTERN` | `k8s-logs-*` | 日志索引模式 |
| `ETCD_METRICS_ENDPOINTS` | `http://192.0.2.10:2381,http://192.0.2.12:2381,http://192.0.2.13:2381` | etcd metrics 端点，逗号分隔；直采不依赖 Prometheus |

### 3.2 镜像与发布

| 变量 | 默认值（示例） | 是否敏感 | 说明 |
|---|---|---|---|
| `HARBOR_URL` | `http://192.0.2.10:18002` | 否 | Harbor API 地址 |
| `HARBOR_USER` | 空 | 低 | Harbor 用户名 |
| `HARBOR_PASSWORD` | 空 | **是** | Harbor 密码；建议运行时注入 |
| `HARBOR_PASS_FILE` | 空 | **是**（文件路径） | 可选：从文件读取 Harbor 密码（如 Docker Secret / Kubernetes Secret 挂载） |
| `JENKINS_URL` | `http://192.0.2.11:30040` | 否 | Jenkins 地址（任务/构建/日志代理） |
| `HELM_BIN` | 系统 PATH 中的 `helm` | 否 | Helm 可执行文件路径 |
| `HELM_BACKUP_DIR` | 运行目录下的备份目录 | 否 | Helm 全量备份快照输出目录 |
| `HELM_CLUSTER_BACKUP` | 空 | 否 | 集群级备份目录覆盖 |
| `HELM_REMOTE_DIR` | 空 | 否 | 远端 Chart/values 目录 |

### 3.3 智能运维与基础设施

| 变量 | 默认值（示例） | 是否敏感 | 说明 |
|---|---|---|---|
| `AIOPS_URL` | `http://192.0.2.10:30090` | 否 | 集群内 AIOps 引擎代理地址 |
| `VM_AGENT_URL` | `http://192.0.2.1:18081` | 否 | 宿主机电源代理地址（vmrun 封装） |
| `VM_AGENT_TOKEN` | 空 | **是** | 宿主机电源代理鉴权令牌；**不内置默认值，必须显式配置** |

---

## 4. 两份配置驱动示例文件

`backend/config/` 目录下的两份 JSON 不是必须项，用于驱动「云原生融合中心」与「SSH 安全防御」的展示内容。仓库中为**脱敏示例**，结构完整、可直接修改适配自己的环境。

### 4.1 `fusion-config.json`

| 顶层字段 | 用途 |
|---|---|
| `version` | 配置版本标识 |
| `sources` | 方案文档来源标注（用于说明每条能力的出处） |
| `centers` | 中心站点定义（主中心 / 云边站点 / 异地灾备），含网络、VIP、RTO/RPO 与目标而非承诺说明 |
| `layers` | 六层容灾定义（平台/数据/应用/服务/发布/网络），含 `signal` 对应 K8s 资源类型 |
| `sites` | 边缘站点清单，含 `nodeMatch` 节点匹配规则 |
| `dataServices` | 数据服务组件清单（监控时序库、告警中心、日志检索、缓存、镜像仓库等）与指标表达式模板 |
| `tenants` | 租户与命名空间映射、环境、资源模式 |

> 设计原则：明确区分「实测」与「规划」。对未建设或未演练的容灾能力在 `note` 中如实说明，不做健康承诺。

### 4.2 `security-config.json`

| 顶层字段 | 用途 |
|---|---|
| `version` / `sourceHost` | 配置版本与被审计主机标识（示例地址） |
| `ipGeo` | IP 归属地人工核实表（示例为文档保留地址） |
| `hardening` | 加固预案（P0/P1/P2 优先级、风险说明、参考命令、验证方法） |
| `investigation` | 取证分析步骤模板（拉日志 → 分类计数 → 来源画像 → 时段定位 → 基线核对） |
| `rootCause` | 根因链模板（直接原因 / 放大因素 / 检测滞后 / 凭据风险）与确定性标注 |
| `playbook` | 五阶段处置流程（检测 → 研判 → 处置 → 加固 → 复盘） |

> **重要边界**：`hardening` 中的命令只是**文本预案**，后端不会自动执行任何系统变更；平台写接口只做登记与审计留痕。

---

## 5. 配置示例

### 5.1 systemd EnvironmentFile

```bash
PORT=8080
STATIC_DIR=/opt/k8s-manager/current/static
KUBECONFIG=/opt/k8s-manager/current/config/kubeconfig
K8M_USERS_FILE=/opt/k8s-manager/users.json
K8M_AUDIT_FILE=/opt/k8s-manager/audit.jsonl
ADMIN_USER=<ADMIN_USER>
ADMIN_PASSWORD=<YOUR_STRONG_PASSWORD>
JWT_SECRET=<YOUR_RANDOM_SECRET>
PROMETHEUS_URL=http://<PROMETHEUS_HOST>:9090
ALERTMANAGER_URL=http://<ALERTMANAGER_HOST>:9093
GRAFANA_URL=http://<GRAFANA_HOST>:3000
ELASTICSEARCH_URL=http://<ES_HOST>:9200
JENKINS_URL=http://<JENKINS_HOST>:8080
HARBOR_URL=http://<HARBOR_HOST>:18002
HARBOR_USER=<HARBOR_USER>
HARBOR_PASS_FILE=/run/secrets/harbor_password
AIOPS_URL=http://<AIOPS_HOST>:30090
VM_AGENT_URL=http://<VM_AGENT_HOST>:18081
VM_AGENT_TOKEN=<VM_AGENT_TOKEN>
ETCD_METRICS_ENDPOINTS=http://<MASTER1>:2381,http://<MASTER2>:2381,http://<MASTER3>:2381
```

### 5.2 开发模式

```bash
export KUBECONFIG="$HOME/.kube/config"
export ADMIN_USER=devadmin
export ADMIN_PASSWORD='<DEV_ONLY_PASSWORD>'
export JWT_SECRET='<DEV_ONLY_SECRET>'
cd backend && PORT=18080 go run .
```

---

## 6. 配置加载顺序与覆盖规则

1. `os.Getenv` / `envOr` 在包初始化或函数调用时读取环境变量。
2. 环境变量为空时使用代码内示例默认值（全部为 RFC 5737 保留地址），保证本地启动不报错。
3. 凭据类变量（`ADMIN_PASSWORD`、`JWT_SECRET`、`VM_AGENT_TOKEN`、`HARBOR_PASSWORD`）**无真实默认值**：前两者随机生成，后两者为空并降级。
4. JSON 配置文件按 `K8M_*` 环境变量 → 运行目录 `config/` → 内置兜底的路径顺序探测，便于 CI/CD 版本目录切换时自动跟随当前版本。

---

## 相关文档

- [部署手册](DEPLOYMENT.md)
- [系统架构](ARCHITECTURE.md)
- [安全模型](SECURITY.md)
