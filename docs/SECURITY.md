# 安全模型与加固指南

> 管理平台持有 Kubernetes 集群访问权限，安全设计遵循「不内置凭据、最小暴露、操作可追溯、写动作有边界」四项原则。

---

## 1. 开源脱敏说明

本仓库发布前已完成系统脱敏：

| 类别 | 处理方式 |
|---|---|
| 主机与集群 IP | 全部映射为 RFC 5737 文档保留地址（`192.0.2.0/24`、`198.51.100.0/24`、`203.0.113.0/24`）与保留 ClusterIP 示例 |
| 账号与口令 | 不内置默认口令；`ADMIN_PASSWORD` 与 `JWT_SECRET` 未配置时由 `crypto/rand` 生成随机值 |
| 访问令牌 | 不内置任何代理 Token；`VM_AGENT_TOKEN`、`HARBOR_PASSWORD` 均为空并降级 |
| 私钥与 kubeconfig | 全部加入 `.gitignore`，仓库内不存在任何密钥文件或用户数据文件 |
| SSH 白名单 / 攻击源 | 配置文件与示例数据中的 IP 均为文档保留地址，不含真实白名单或攻击记录 |
| 界面截图 | 由前端示例数据渲染生成，不含真实主机、域名、账号或日志内容 |

---

## 2. 认证与授权

### 2.1 认证链路

```text
POST /api/login {username, password}
    → users.json 中 bcrypt 校验
    → 签发 HS256 JWT（8 小时，含 username / role / displayName）
    → 后续请求 Authorization: Bearer <JWT>
    → parseIdentity 校验签名与过期
    → 实时回查用户表（存在且启用才放行）
```

- **实时失效**：用户被删除或停用后，其令牌在下次请求即被拒绝，无需等待过期。
- **Legacy 兼容**：旧版本不含 role 的令牌按兼容分支处理，直到自然过期。
- **WebSocket 鉴权**：`/api/topology/watch` 支持 `?token=` 传参，避免浏览器无法设置请求头的限制。

### 2.2 三级 RBAC

| 角色 | 允许 | 禁止 |
|---|---|---|
| `viewer` | 所有 GET 查询 | 全部写操作 |
| `operator` | 资源扩缩容/重启/删除、Helm 操作、CI/CD 触发、监控处置登记等 | 用户管理、角色变更、平台设置 |
| `admin` | 全部功能 | — |

前端 `router.js` 的 `adminOnly` 与后端 `requireAdmin` 形成双保险。

### 2.3 凭据存储

- 用户密码以 **bcrypt** 哈希存储于 `K8M_USERS_FILE`，不存明文。
- 审计记录 `audit.go` **只记录请求元数据，不记录请求体**，避免把密码、Secret、Token 写入日志。
- Kubernetes `Secret` 在资源详情与 Helm 全景中**仅列名称、类型与键数量，不展示值**。

---

## 3. 生产加固清单

### 3.1 必做项（P0）

| 项 | 操作 |
|---|---|
| 设置强凭据 | 运行时注入 `ADMIN_PASSWORD` 与 `JWT_SECRET`，不要用随机临时值长期运行 |
| 保护 kubeconfig | 文件权限 `600`，置于仓库外；集群内运行优先使用 ServiceAccount |
| 最小权限 | 为平台 ServiceAccount 裁剪 ClusterRole，避免无必要地授予 `cluster-admin` |
| 限制访问来源 | 仅内网 / VPN 可访问；若经公网必须加 TLS + 访问控制（白名单 / SSO 代理） |
| 保护用户文件 | `K8M_USERS_FILE` 指向持久化目录并定期备份，权限 `600` |
| 关闭不必要模块 | 未使用的外部系统与写操作入口不要配置对应地址 |

### 3.2 建议项（P1）

| 项 | 操作 |
|---|---|
| 反向代理 TLS | Nginx / Traefik 终止 TLS，并正确转发 WebSocket Upgrade 头 |
| 日志集中采集 | 将 `K8M_AUDIT_FILE` 与安全/监控活动日志接入集中日志平台 |
| 定期轮换密钥 | 定期更换 `JWT_SECRET`、`HARBOR_PASSWORD`、`VM_AGENT_TOKEN`（轮换后需重新登录） |
| 版本固定 | 生产使用固定版本目录 + 软链切换，保留可回滚版本 |
| 变更审批 | 对级联删除、卸载 Release、集群升级等动作建立审批流程 |

### 3.3 写动作边界

以下模块的 POST 接口**只登记动作与审计留痕，不直接修改宿主机系统配置**：

- SSH 安全防御加固预案（`POST /api/security/harden`）
- 监控中心处置登记（`POST /api/monitor/handle`）
- 融合中心容灾演练 / 边缘批量下发登记（`POST /api/fusion/dr/drill`、`/api/fusion/edge/batch`）

真正的系统加固须由运维人员在受控会话中按预案执行并复核。

---

## 4. 常见风险与应对

| 风险 | 说明 | 应对 |
|---|---|---|
| 平台成为集群提权入口 | 平台可读写集群资源 | 最小权限 ClusterRole + 访问白名单 + 审计 |
| 令牌泄露 | `?token=` 会出现在代理日志中 | 仅在内网/HTTPS 下使用，定期轮换 `JWT_SECRET` |
| 用户文件丢失 | 默认路径无写权限时退到临时目录，重启后用户表重建 | 显式设置 `K8M_USERS_FILE` 到持久化目录 |
| 反向代理未转发 WS | 拓扑实时推送失效 | 配置 `Upgrade` / `Connection` 头与较长 `proxy_read_timeout` |
| 上游凭据暴露 | Harbor / VM Agent 凭据不应下发到浏览器 | 全部由后端代理注入，前端不接触上游凭据 |

---

## 5. 漏洞反馈

如发现安全问题，请通过仓库 Issue（标注 `[Security]`）或私有安全渠道反馈，包含：

1. 影响版本与部署形态
2. 复现步骤（**不要包含任何真实凭据或生产数据**）
3. 影响范围与建议修复方式

维护者会在确认后发布修复版本并在 CHANGELOG 中致谢。

---

## 相关文档

- [部署手册](DEPLOYMENT.md)
- [配置说明](CONFIGURATION.md)
- [系统架构](ARCHITECTURE.md)
