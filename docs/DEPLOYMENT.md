# 部署手册

> 覆盖本地开发、单机生产、集群内运行三种形态，以及 CI/CD、版本回滚、健康检查与故障排查。所有地址与凭据均使用占位符，请按实际环境替换。

---

## 目录

- [1. 部署形态选型](#1-部署形态选型)
- [2. 前置条件](#2-前置条件)
- [3. 获取与准备 kubeconfig](#3-获取与准备-kubeconfig)
- [4. 方式一：本地一键启动](#4-方式一本地一键启动)
- [5. 方式二：生产单端口 + systemd](#5-方式二生产单端口--systemd)
- [6. 方式三：集群内部署](#6-方式三集群内部署)
- [7. 方式四：Git Push 自动构建部署（CI/CD）](#7-方式四git-push-自动构建部署cicd)
- [8. 环境变量与安全注入](#8-环境变量与安全注入)
- [9. 健康检查与验证](#9-健康检查与验证)
- [10. 版本回滚](#10-版本回滚)
- [11. 备份与恢复](#11-备份与恢复)
- [12. 常见问题排查](#12-常见问题排查)

---

## 1. 部署形态选型

| 形态 | 适用场景 | 优点 | 注意点 |
|---|---|---|---|
| 本地一键启动 | 开发调试、功能验证、Homelab | `bash start.sh` 一条命令 | 前台运行，进程退出即停止 |
| 单机 + systemd | 生产常用，部署在集群 master 或运维跳板机 | 开机自启、日志由 journald 管理、版本可回滚 | 需限制监听来源与端口暴露 |
| 集群内 Deployment | 希望平台自身也受 K8s 编排 | 自动重启、无需分发 kubeconfig | 需维护 ServiceAccount RBAC 与持久化卷 |
| Git Push CI/CD | 团队多人协作、频繁发版 | 推送即构建、原子切换、失败自动回滚 | 需自建裸仓库与 post-receive hook |

---

## 2. 前置条件

| 项 | 要求 | 说明 |
|---|---|---|
| Go | ≥ 1.22 | 后端编译；生产运行只需编译好的二进制 |
| Node.js | ≥ 18 | 仅首次构建前端或开发模式需要 |
| Kubernetes | ≥ 1.24（client-go v0.27 适配） | 需具备 apiserver 网络可达性 |
| kubeconfig | 具备集群资源读写权限 | 生产建议按最小权限裁剪，见 [SECURITY.md](SECURITY.md) |
| 可选组件 | metrics-server / Prometheus / Elasticsearch / Jenkins / Harbor / Helm / AIOps | 按需开启，未配置时对应模块降级显示，不影响核心功能 |

**端口规划**（示例）：

| 端口 | 用途 |
|---|---|
| `<APP_PORT>`（默认 8080） | 平台 HTTP 服务（静态页面 + `/api/*` + WebSocket） |
| `<K8S_APISERVER_PORT>`（6443 或 16443） | 访问 Kubernetes apiserver |
| `<ETCD_METRICS_PORT>`（2381） | etcd 存储直采（可选） |

---

## 3. 获取与准备 kubeconfig

### 3.1 从集群 master 复制

```bash
mkdir -p backend/config
scp root@<K8S_MASTER_IP>:/etc/kubernetes/admin.conf backend/config/kubeconfig
chmod 600 backend/config/kubeconfig
```

> `backend/config/kubeconfig` 已加入 `.gitignore`，**绝不提交到仓库**。

### 3.2 使用环境变量指定

```bash
export KUBECONFIG=/etc/kubernetes/admin.conf
```

查找优先级：`KUBECONFIG` 环境变量 → `backend/config/kubeconfig` → 集群内 ServiceAccount（`rest.InClusterConfig()`）。

### 3.3 集群内最小权限建议

生产环境不要把 `cluster-admin` 直接授予平台。建议创建专用 ServiceAccount 并按命名空间/资源类别裁剪 ClusterRole：

```yaml
apiVersion: v1
kind: ServiceAccount
metadata:
  name: k8s-manager
  namespace: <MANAGER_NAMESPACE>
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: k8s-manager
rules:
  - apiGroups: ["", "apps", "batch", "networking.k8s.io", "policy", "autoscaling", "storage.k8s.io", "rbac.authorization.k8s.io"]
    resources: ["*"]
    verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
  - apiGroups: ["metrics.k8s.io"]
    resources: ["nodes", "pods"]
    verbs: ["get", "list"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: k8s-manager
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: k8s-manager
subjects:
  - kind: ServiceAccount
    name: k8s-manager
    namespace: <MANAGER_NAMESPACE>
```

> 若仅授予只读权限，把 `verbs` 缩为 `["get", "list", "watch"]` 并配置平台 `viewer` 角色即可。

---

## 4. 方式一：本地一键启动

```bash
# 1. 放置 kubeconfig（见第 3 节）
# 2. 设置凭据（强烈建议）
export ADMIN_USER='<ADMIN_USER>'
export ADMIN_PASSWORD='<YOUR_STRONG_PASSWORD>'
export JWT_SECRET='<YOUR_RANDOM_SECRET>'

# 3. 启动（生产模式：自动构建前端并集成到 backend/static）
bash start.sh
# 或指定端口
PORT=18080 bash start.sh
```

`start.sh` 的执行流程：

```text
检查 kubeconfig
    ↓
go build -o k8s-manager.exe .
    ↓
若 backend/static/index.html 不存在：
    cd frontend && npm install && npm run build
    cp -r dist/* ../backend/static/
    ↓
exec env PORT=$PORT ./k8s-manager.exe
```

打开 `http://localhost:<APP_PORT>`。若未设置 `ADMIN_PASSWORD`，启动日志会打印本次随机生成的初始密码：

```text
[auth] 未设置 ADMIN_PASSWORD，已为初始管理员 admin 生成随机密码：xxxxxxxxxxxx（仅输出到本次启动日志，请妥善保存；生产环境请显式配置）
```

**开发模式**（前后端热更新）：

```bash
bash start.sh dev
```

- 后端：`http://127.0.0.1:18080`
- 前端：`http://127.0.0.1:5173`，代理 `/api` 到 `127.0.0.1:8080`（在 `frontend/vite.config.js` 中调整）

---

## 5. 方式二：生产单端口 + systemd

### 5.1 编译并集成前端

```bash
# 前端构建
cd frontend
npm ci
npm run build

# 后端编译（静态链接，便于跨环境分发）
cd ../backend
CGO_ENABLED=0 go build -trimpath -o k8s-manager-server .

# 组装运行目录
mkdir -p /opt/k8s-manager/current
cp k8s-manager-server /opt/k8s-manager/current/
cp -r ../frontend/dist /opt/k8s-manager/current/static
cp -r config /opt/k8s-manager/current/config
chmod +x /opt/k8s-manager/current/k8s-manager-server
chmod 600 /opt/k8s-manager/current/config/kubeconfig
```

### 5.2 环境变量文件（权限 600）

创建 `/opt/k8s-manager/k8s-manager.env`：

```bash
PORT=<APP_PORT>
STATIC_DIR=/opt/k8s-manager/current/static
KUBECONFIG=/opt/k8s-manager/current/config/kubeconfig
K8M_USERS_FILE=/opt/k8s-manager/users.json
K8M_AUDIT_FILE=/opt/k8s-manager/audit.jsonl
ADMIN_USER=<ADMIN_USER>
ADMIN_PASSWORD=<YOUR_STRONG_PASSWORD>
JWT_SECRET=<YOUR_RANDOM_SECRET>
PROMETHEUS_URL=http://<PROMETHEUS_HOST>:<PROMETHEUS_PORT>
ELASTICSEARCH_URL=http://<ES_HOST>:<ES_PORT>
JENKINS_URL=http://<JENKINS_HOST>:<JENKINS_PORT>
HARBOR_URL=http://<HARBOR_HOST>:<HARBOR_PORT>
HARBOR_USER=<HARBOR_USER>
HARBOR_PASSWORD=<HARBOR_PASSWORD>
AIOPS_URL=http://<AIOPS_HOST>:<AIOPS_PORT>
```

```bash
chmod 600 /opt/k8s-manager/k8s-manager.env
```

> `.env` 文件含凭据，务必放在仓库外并限制权限；也可用 systemd 的 `Environment=` 或 secret 管理工具注入。

### 5.3 systemd 单元

创建 `/etc/systemd/system/k8s-manager.service`：

```ini
[Unit]
Description=K8s Manager - Kubernetes Cluster Management Platform
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=/opt/k8s-manager/current
EnvironmentFile=/opt/k8s-manager/k8s-manager.env
ExecStart=/opt/k8s-manager/current/k8s-manager-server
Restart=on-failure
RestartSec=5
LimitNOFILE=65536
StandardOutput=journal
StandardError=journal

[Install]
WantedBy=multi-user.target
```

```bash
systemctl daemon-reload
systemctl enable --now k8s-manager
systemctl status k8s-manager
journalctl -u k8s-manager -f
```

### 5.4 反向代理与访问控制（推荐）

平台持有集群权限，切勿直接暴露到公网。推荐置于内网或 VPN 之后，经 Nginx 增加 TLS 与访问白名单：

```nginx
server {
    listen 443 ssl;
    server_name <MANAGER_DOMAIN>;

    # SSL 证书配置（略）

    # 限制来源 IP（按实际环境配置）
    allow <TRUSTED_CIDR>;
    deny all;

    location / {
        proxy_pass http://127.0.0.1:<APP_PORT>;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        # WebSocket 支持（拓扑实时推送）
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_read_timeout 3600s;
    }
}
```

---

## 6. 方式三：集群内部署

平台可以Deployment 形式运行在被管理集群内，使用 ServiceAccount 认证，无需分发 kubeconfig。

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: k8s-manager
  namespace: <MANAGER_NAMESPACE>
spec:
  replicas: 1
  selector:
    matchLabels: { app: k8s-manager }
  template:
    metadata:
      labels: { app: k8s-manager }
    spec:
      serviceAccountName: k8s-manager
      containers:
        - name: k8s-manager
          image: <YOUR_REGISTRY>/k8s-manager:<TAG>
          ports:
            - containerPort: 8080
          env:
            - name: PORT
              value: "8080"
            - name: STATIC_DIR
              value: /app/static
            - name: K8M_USERS_FILE
              value: /data/users.json
            - name: K8M_AUDIT_FILE
              value: /data/audit.jsonl
            - name: ADMIN_USER
              valueFrom: { secretKeyRef: { name: k8s-manager-auth, key: ADMIN_USER } }
            - name: ADMIN_PASSWORD
              valueFrom: { secretKeyRef: { name: k8s-manager-auth, key: ADMIN_PASSWORD } }
            - name: JWT_SECRET
              valueFrom: { secretKeyRef: { name: k8s-manager-auth, key: JWT_SECRET } }
          volumeMounts:
            - name: data
              mountPath: /data
          readinessProbe:
            httpGet: { path: /api/health, port: 8080 }
            initialDelaySeconds: 5
            periodSeconds: 10
          livenessProbe:
            httpGet: { path: /api/health, port: 8080 }
            initialDelaySeconds: 15
            periodSeconds: 20
          resources:
            requests: { cpu: 100m, memory: 128Mi }
            limits: { cpu: 500m, memory: 512Mi }
      volumes:
        - name: data
          persistentVolumeClaim:
            claimName: k8s-manager-data
---
apiVersion: v1
kind: Service
metadata:
  name: k8s-manager
  namespace: <MANAGER_NAMESPACE>
spec:
  selector: { app: k8s-manager }
  ports:
    - { port: 8080, targetPort: 8080 }
```

镜像构建示例（多阶段）：

```dockerfile
FROM golang:1.22-alpine AS builder
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 go build -trimpath -o /out/k8s-manager .

FROM node:20-alpine AS web
WORKDIR /src/frontend
COPY frontend/package*.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

FROM alpine:3.20
RUN apk add --no-cache ca-certificates helm
WORKDIR /app
COPY --from=builder /out/k8s-manager /app/k8s-manager
COPY --from=web /src/frontend/dist /app/static
EXPOSE 8080
ENTRYPOINT ["/app/k8s-manager"]
```

> 多副本部署时，`users.json` / `audit.jsonl` 等文件型存储需使用支持多读写的共享卷（如 RWX PVC），或将 `replicas` 保持为 1。

---

## 7. 方式四：Git Push 自动构建部署（CI/CD）

适合有多个 Jenkins/GitLab/自建裸仓库的场景。核心思路是「**版本目录 + current 软链原子切换 + 健康检查失败自动回滚**」。

```text
本地 git push (master)
        │
        ▼
部署服务器裸仓库 /srv/git/<REPO>.git
        │  post-receive hook 触发
        ▼
  ① git archive 导出代码到构建工作目录
  ② CGO_ENABLED=0 go build 编译后端
  ③ npm ci && npm run build 构建前端
  ④ 组装为 release-<时间>-<commit>/
  ⑤ ln -sfn 原子切换 /opt/k8s-manager/current
  ⑥ systemctl restart k8s-manager + /api/health 健康检查
        │
        ├─ 成功 → 保留最近 N 个版本，清理更旧版本
        └─ 失败 → 切回上一个版本并重启
```

本仓库提供 `deploy.sh` 作为客户端一键推送脚本：

```bash
DEPLOY_REMOTE=prod \
DEPLOY_KEY=~/.ssh/<DEPLOY_KEY> \
DEPLOY_HOST=<DEPLOY_HOST> \
bash deploy.sh "feat: 更新说明"
```

关键设计：

- **原子切换**：`current` 软链指向完整版本目录，避免替换文件过程中的半新半旧状态。
- **自动回滚**：健康检查失败自动切回上一版本。
- **凭证隔离**：kubeconfig 与 `.env` 放在运行目录之外，不进 Git。
- **版本保留**：建议保留最近 5 个版本以便快速回滚。

详细流程与运维命令见 [CICD.md](../CICD.md)。

---

## 8. 环境变量与安全注入

完整 34 个变量见 [CONFIGURATION.md](CONFIGURATION.md)。生产注入原则：

1. **凭据只走运行时**：`ADMIN_PASSWORD`、`JWT_SECRET`、`HARBOR_PASSWORD`、`VM_AGENT_TOKEN` 通过 systemd EnvironmentFile、K8s Secret 或密钥管理服务注入，绝不写入代码或提交。
2. **管理员口令随机化**：若未设置 `ADMIN_PASSWORD`，首次启动会生成随机密码并打印到启动日志；建议首次登录后立即在「用户与角色」页面修改。
3. **用户文件持久化**：指定 `K8M_USERS_FILE` 到持久目录，避免临时目录清理导致用户表丢失并重新生成随机口令。
4. **审计与活动留痕**：指定 `K8M_AUDIT_FILE`、`K8M_MONITOR_LOG`、`K8M_SECURITY_LOG` 等路径，便于集中采集。

---

## 9. 健康检查与验证

### 9.1 接口级验证

```bash
# 健康检查（无需鉴权）
curl -s http://127.0.0.1:<APP_PORT>/api/health
# 期望：{"status":"ok","version":"v1.xx.x"}

# 登录获取令牌（密码仅在当前命令中使用，勿落盘）
curl -s -X POST http://127.0.0.1:<APP_PORT>/api/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"<ADMIN_USER>","password":"<YOUR_STRONG_PASSWORD>"}'

# 带令牌访问概览
curl -s -H "Authorization: Bearer <JWT>" http://127.0.0.1:<APP_PORT>/api/overview
```

### 9.2 页面级验收清单

| 序号 | 检查项 | 预期结果 |
|---|---|---|
| 1 | 打开登录页 | 页面正常渲染，无控制台报错 |
| 2 | 登录后进入 Dashboard | 节点数、Pod 数、命名空间数与集群实际一致 |
| 3 | 节点管理 | 节点 Ready 状态、CPU/内存指标正确（需 metrics-server） |
| 4 | 资源列表 | Deployment/Pod/Service 等可正常列出并查看 YAML |
| 5 | 服务拓扑 | 关联图渲染，点击节点弹出运维详情 |
| 6 | WebSocket 推送 | 扩缩容一个测试 Deployment，拓扑自动刷新 |
| 7 | 审计日志 | 写操作有对应记录且不含请求体 |
| 8 | 权限控制 | `viewer` 账号无法执行写操作，用户管理页不可见 |

---

## 10. 版本回滚

### 10.1 systemd 部署

```bash
# 用历史版本目录替换 current 软链
ls -1dt /opt/k8s-manager-releases/release-*
ln -sfn /opt/k8s-manager-releases/release-<TARGET> /opt/k8s-manager/current
systemctl restart k8s-manager
curl -s http://127.0.0.1:<APP_PORT>/api/health
```

### 10.2 CI/CD 部署

若部署机配置了 `k8s-manager-rollback` 命令：

```bash
# 回滚到上一版本
k8s-manager-rollback

# 回滚到指定版本
k8s-manager-rollback release-<时间>-<commit>
```

### 10.3 集群内部署

```bash
kubectl rollout undo deployment/k8s-manager -n <MANAGER_NAMESPACE>
kubectl rollout status deployment/k8s-manager -n <MANAGER_NAMESPACE>
```

---

## 11. 备份与恢复

| 数据 | 位置 | 备份建议 |
|---|---|---|
| kubeconfig | `backend/config/kubeconfig` 或外部路径 | 与集群 admin.conf 同等密级，离线加密保存 |
| 用户表 | `K8M_USERS_FILE` | 随系统配置定期备份，权限 600 |
| 审计与活动日志 | `K8M_AUDIT_FILE` 等 | 按天轮转并集中采集 |
| Helm 备份快照 | `HELM_BACKUP_DIR` | 平台「Helm 备份中心」可一键全量导出并生成 sha256 清单 |
| etcd 快照 | 集群侧定时任务 | 由集群运维体系负责，平台仅展示监测值 |

恢复时注意保持用户文件与 `JWT_SECRET` 一致，否则旧令牌会全部失效（需重新登录）。

---

## 12. 常见问题排查

| 现象 | 可能原因 | 排查命令 / 处理 |
|---|---|---|
| 启动报 `K8s 客户端初始化失败` | kubeconfig 路径错误、apiserver 不可达或证书过期 | `kubectl --kubeconfig=<PATH> cluster-info`；检查 `KUBECONFIG` 与防火墙 |
| 启动成功但节点指标全为 `-` | 未安装 metrics-server | `kubectl top nodes`；安装 metrics-server 后重启平台 |
| 页面空白或接口 404 | `STATIC_DIR` 指向错误，或未构建前端 | 检查 `<STATIC_DIR>/index.html` 是否存在；重新 `npm run build` 并复制 |
| 登录后立即跳回登录页 | `JWT_SECRET` 变更或用户被停用 | 检查启动日志与用户表；重新登录 |
| WebSocket 拓扑不实时更新 | 反向代理未升级 Connection 头，或 RBAC 权限不足 | Nginx 增加 `Upgrade`/`Connection` 配置；检查 Informer watch 权限 |
| Prometheus / ELK / Jenkins 模块空数据 | 对应环境变量未配置或上游不可达 | 在服务器上 `curl <UPSTREAM_URL>`；核对环境变量 |
| 中文路径下 Git SSH 失败 | 私钥路径含中文被 shell 截断 | 使用正斜杠路径并加引号，或把私钥放到无中文路径 |
| 同一镜像 tag 更新后页面未变 | 运行目录未重启或浏览器缓存 | 重启服务并强刷浏览器；CI/CD 场景执行版本目录切换 |

---

## 相关文档

- [系统架构](ARCHITECTURE.md)
- [配置全表](CONFIGURATION.md)
- [CI/CD 说明](../CICD.md)
- [安全模型](SECURITY.md)
