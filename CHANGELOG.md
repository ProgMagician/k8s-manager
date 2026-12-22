# K8S 集群管理平台 · 变更留痕记录

> 项目：`k8s-manager`（Go + client-go 后端 / Vue 3 + Element Plus 前端）
> 线上地址：http://192.0.2.10:18080 （账号 `admin/admin`）
> 部署方式：本地 `git push prod master` → 服务器 `post-receive` 钩子自动拉取、编译、构建前端、原子切换 release 软链、重启 systemd、失败自动回滚
> 记录原则：每一次功能/UI 变更都写清「为什么改 → 改了什么 → 改了哪些文件 → 怎么验证 → 对应提交」，便于回溯与复现。

---

## 一、变更时间线

### ① `21d4d52` — feat: 服务拓扑升级为运维工作台

**背景**：原「服务拓扑」页只是只读架构图，只回答「谁连着谁」，不回答「健康不健康、有没有风险」；图例里的 Ingress/TLS/ConfigMap/PVC 根本没画出来；下方「资源用途明细」只有静态文字，没有状态、没有可操作入口。

**改动**：

| 方向 | 内容 |
|---|---|
| 全资源关联 | 新增 Node、StorageClass 两类节点；Secret 按 TLS/被引用拆分出「TLS 证书」；新增 `Pod → Node`（调度）、`PVC → StorageClass`（供应）两类边；配置/存储用灰色虚线 |
| 健康状态 | 新增 `backend/topology_health.go`：节点（Ready/内存压力/磁盘压力/进程压力/cordon）、Pod（CrashLoop/ImagePull/OOM/重启次数/能否调度）、工作负载（副本就绪比）、Service（有无后端端点）、Ingress（路由/TLS 证书缺失与临期）、PVC（Bound/Pending/Lost）、证书（X.509 到期时间）四级分级：绿/黄/红/灰 |
| 运维详情 | 新增 `backend/topology_detail.go` + `GET /api/topology/detail`：概要、规格、容器 requests/limits、镜像 tag、重启次数、运行时长、状态条件、事件、关联对象、原始 YAML；Secret 只列键名不泄露值 |
| 实时推送 | 新增 `backend/topology_watch.go`：client-go SharedInformer 监听 12 类对象 → 1.5s 去抖 → 重建拓扑 → WebSocket 推送；浏览器断线自动降级为 15s 轮询并自动重连 |
| 前端 | 拓扑页重写：健康概览卡片、「需要关注」问题清单、节点按状态着色（严重项红点闪烁）、点节点弹运维详情抽屉、明细表增加状态列与操作入口（详情/日志/滚动重启/删除影响分析）、导出架构说明含健康概览与问题清单 |

**涉及文件**：`backend/topology.go`、`backend/topology_health.go`（新）、`backend/topology_detail.go`（新）、`backend/topology_watch.go`（新）、`backend/auth.go`、`backend/main.go`、`backend/go.mod`/`go.sum`（新增 `github.com/gorilla/websocket v1.5.3`）、`frontend/src/views/Topology.vue`

**验证**：
- 全集群拓扑接口：207 节点 / 268 边，构建耗时 1.1s；健康分布 healthy 169 / warning 27 / critical 11
- Pod 详情接口实测返回：所在节点 k8s-node01、Pod IP 172.16.0.10、QoS Burstable、重启 0 次、运行时长 7 小时 18 分、容器 `aiops-engine:v1` tag=v1、requests `cpu=50m memory=32Mi`、limits `cpu=300m memory=128Mi`、4 条状态条件、1 条事件、3 个关联对象、YAML 11.7KB
- WebSocket：握手 `101 Switching Protocols`，首帧即推拓扑；创建/删除一个探针 ConfigMap 后 1.5s 内收到新拓扑帧（`PUSH_OK`）
- 无头 Edge 截图逐项核对渲染效果，修正了 Pod 优先级打印成指针值的缺陷

**顺带发现的集群真实问题**：Node `k8s-node02` Kubelet 停止上报、kube-apiserver 与 node-exporter 容器 OOMKilled(137)、多个 Service 无后端端点——原只读架构图完全看不出来。

---

### ② `1b0bbb6` — docs: 补充服务拓扑工作台的能力与接口说明

**改动**：README 的「已实现功能」表新增服务拓扑工作台一行；「API 一览」补充 `/api/topology`、`/api/topology/detail`、`/api/topology/watch`、`/api/topology/preview` 四个接口。

---

### ③ `90cd3c1` — fix: 拓扑连线重排（分层分列 + 压缩空列 + 平缓走线 + 箭头 + 重心排序）

**背景**：用户反馈「这个线画的有点乱」。根因是原来按**资源类型**分 12 列（工作负载还拆成 Deployment/StatefulSet/DaemonSet 三列），中间夹大量空列，`Service → Pod` 要横跨 4 个空列，曲线被拉成大弧线甩过半个画布。

**改动**：
1. 改为按**层级**分列：入口 / 服务 / 工作负载 / Pod / 节点 / 配置与证书 / 存储 / StorageClass；空层自动压缩。aiops 从 6 列变 4 列，全集群从 12 列变 6 列
2. 贝塞尔控制点由 50% 收到 30%（跨层收到 12%），曲线明显变平
3. 线尾加箭头，按关系类型着色，方向可辨
4. 重心排序（barycenter，4 轮扫描）：按上游节点平均位置排列，减少连线交叉
5. 同一对节点的多条关系纵向错开 5px
6. 跨层越远走线越淡（0.68 / 0.45 / 0.32），悬停时仅高亮相关连线（其余 0.07）
7. 新增「适应宽度 / 缩放」控件；URL 支持 `?namespace=xxx` 直达指定命名空间

**验证**：无头 Edge 截图对比，aiops 视图由「横跨 4 空列的大弧线」变为「4 列、平直、无交叉」。

---

### ④ `57fb4bf` — fix: 连线改为正交走线 + 扇形收口 + 关系过滤 + 图例

**背景**：用户再次反馈「这个线画的还是乱」。复查上一版截图发现：贝塞尔曲线**会从节点框上横穿过去**（`Service → Pod` 的斜线正好压在 Deployment 方块上），这是「乱」的真正来源，光调曲线参数解决不了。

**改动**：
1. **正交走线（正交布线）**：所有列共用同一套行网格，节点框之间天然留有「行间隙通道」
   - 相邻层：`源框右侧 → 走廊竖降 → 目标框左侧`（L 形，圆角）
   - 跨层：先落进「行间隙通道」水平走线，再抬升进入目标
   - 由此保证**任何一条线都不会从节点框上横穿**
2. **扇形收口**：同一目标的多条入线在目标框左边沿上下展开（最多 ±22px），像母线一样收口，而不是挤在一点
3. **源端走廊道次**：同一源的多条出线在走廊内错开
4. **行间隙通道最多 6 条道次**，跨层长线在通道内平行排列
5. **关系类型过滤**：工具栏新增「关系类型」多选，可单独隐藏配置/存储类长线
6. **关系图例**：底部新增 9 种关系类型的线型 + 箭头示例
7. **修复 URL 参数竞态**：`app.mount()` 未等待 `router.isReady()`，导致 `route.query.namespace` 在首屏可能为空、`?namespace=aiops` 失效。改为 `await router.isReady()` 后再取，并加 `watch` 响应地址栏变化

**涉及文件**：`frontend/src/views/Topology.vue`

**验证**：无头 Edge 截图确认——aiops 视图连线为带圆角折线、无横穿节点框、无 X 形交叉、箭头落在目标框左缘；全集群视图 Pod→节点呈规整扇形收口，灰色虚线在行间隙通道内平行排布。

---

### ⑤ `552cf84` — fix: 升级助手备份列表「大小」列显示成属主 root

**背景**：用户反馈升级助手页面的备份表格里，「大小」列显示的是 `root`，明显不对。

**根因**：旧实现执行 `ls -lh --time-style='+%Y-%m-%d %H:%M'` 后，用**固定位置**取字段：`f[len(f)-5]` 当大小、`f[len(f)-3] + " " + f[len(f)-2]` 当时间。但 `ls` 的输出列数随时间格式、权限位、链接数变化——本例中时间被格式化成 `2026-11-27 09:05`（含空格，占两个字段），导致字段整体错位一位：取到的「大小」实际是**属主/属组**字段（root），而时间因为恰好也错位一格，反而显示正确，掩盖了问题。

**改动**：
1. 不再解析 `ls` 文本，改为直接读目录项（`os.ReadDir`）取真实字节数与文件 mtime
2. 平台部署在 master01 上、备份目录也在本机 → 读本机目录；读不到（平台部署在别处）再回退 SSH，且 SSH 路径改用 `find -printf '%f\t%s\t%TY-%Tm-%Td %TH:%TM\t%h'` 取明确字段，不依赖列位置
3. 「大小」改为人类可读（`38.0 MB` / `22.9 KB`），同时返回精确字节数 `bytes` 供 tooltip 展示
4. 表格新增「类型」列区分 `etcd 快照` / `证书配置`；列表按时间倒序

**涉及文件**：`backend/upgrade.go`、`frontend/src/views/Upgrade.vue`

**验证**：
- 线上接口实测返回 6 条：`snapshot-20261127-124455.db / etcd / 39821344 / 38.0 MB / 2026-11-27 12:44`、`k8s-config-20261127-124457.tar.gz / config / 23400 / 22.9 KB / 2026-11-27 12:44`，与服务器 `ls -lh` 的实际值一致
- 无头 Edge 截图核对页面渲染：「大小」列显示 `38.0 MB` / `22.9 KB`，「类型」列标签正常

---

### ⑥ `3527212` — feat: 升级助手新增备份保留策略（保留份数/天数、自动清理、清理预览）

**背景**：用户提出「备份能不能弄个保留周期、或者只保留最新的」——原来的备份列表只会无限增长，etcd 快照每份 38 MB，跑几次就把磁盘吃满。

**改动**：

**后端**（`backend/upgrade.go`）
1. 新增 `GET/POST /api/backup/retention`：查看/保存保留策略，返回「列表 + 占用统计 + 待清理清单」
2. 新增 `POST /api/backup/cleanup`：按策略清理，支持 `{"dryRun":true}` **先预览**（将要删哪些、释放多少）再确认删除
3. 保留判定规则：一份备份只要满足「在保留份数之内」**或**「在保留天数之内」任一条件就保留；只有两条都不满足（超出份数**且**超过天数）才清理。某个维度填 `0` 表示该维度不限制；两个都填 `0` 表示完全不清理
4. 策略持久化到 `/opt/k8s-manager/retention.json`——**不能放在 release 目录**，否则 CI/CD 切换软链后策略就丢了
5. `POST /api/backup/run` 执行备份后按策略自动清理，结果随响应返回（`cleanup.autoCleaned/deleted/freedSize`）

**前端**（`frontend/src/views/Upgrade.vue`）
1. 保留策略工具条：保留份数、保留天数、「备份后自动清理」开关、保存按钮
2. 统计条：共 N 份 / 占用 X / 保留 N 份 / 待清理 N 份（橙色警示）
3. 表格新增「保留状态」（保留/将清理标签）与「天数」列
4. 「清理旧备份」按钮 + 清理预览对话框（列出将被删除的文件与释放空间，二次确认）

**实现中踩到并修掉的两个坑**：
- 初版判定用「超出份数 **且** 超过天数」且「未超天数即视为受保护」，导致「只设份数、不限天数」时永远不清理 → 改为「某一维度不限制时，该维度不保护文件」
- 初版 `loadRetention` 对 `0` 值套用默认值（0 被悄悄改回 5 份/30 天），导致「保留 1 份」保存后无效 → 改为策略文件里的值全部生效（含 0）

**验证**（本地用 6 个不同年龄的模拟备份文件，覆盖 5 种策略组合）：

| 策略 | 保留 | 待清理 | 结果 |
|---|---|---|---|
| 2 份 / 30 天 | 4 | 2 | `snapshot-d.db(35d)`、`config-a.tar.gz(60d)` |
| 1 份 / 不限天数 | 1 | 5 | 仅留最新一份 |
| 不限份数 / 30 天 | 4 | 2 | 仅清理超 30 天的 |
| 不限 / 不限 | 6 | 0 | 不清理 |
| 默认 5 份 / 30 天 | 5 | 1 | — |

- `dryRun` 预览后文件数不变（6 → 6），实际清理后变为 4，释放 38.0 MB
- 线上实测：默认策略 5 份/30 天，当前 6 份备份（114 MB）全部在 30 天内 → 待清理 0，**未误删任何文件**；`dryRun` 返回「当前策略下没有需要清理的备份」

---

### ⑦ — feat: Helm 应用管理升级为「全景详情」（Release 级 K8s 资源明细 + 告警事件 + 表格信息增强）

**背景**：用户反馈 Helm Releases 页面「不够详细，越详细越好」——原来详情抽屉只有 Values 和 Manifest 两个只读文本框，看不到一个 Release 实际部署出来的 Pod/Service/Ingress/PVC 明细，也看不到 NOTES、首次部署时间、App 版本、告警事件这些运维关键信息。

**改动**：

**后端**（`backend/helm_manage.go` + `main.go` 路由）
1. 新增 `GET /api/helm/releases/:namespace/:name/overview`，一次返回三块内容：
   - **helm status -o json 全量元信息**：chart 名/版本/appVersion、首次部署、最后部署、操作描述（Install complete/Upgrade complete 等）、部署 NOTES、当前 revision、helm 记录版本
   - **关联 K8s 资源明细**（client-go 按实例标签 `app.kubernetes.io/instance=<release>` 查询，查不到自动降级尝试老标签 `release=<release>`）：
     - 工作负载（Deployment/StatefulSet/DaemonSet）：副本就绪/期望/已更新/可用、容器镜像、年龄
     - Pod 明细：名称、阶段、就绪容器比、**重启次数**、节点、Pod IP、镜像、年龄
     - Service：类型/ClusterIP/端口映射（含 nodePort）
     - Ingress：Hosts、路由后端（path→svc:port）
     - PVC：Bound 状态、容量、StorageClass、年龄
     - ConfigMap/Secret：只列名称/条目数/类型，**不展示内容**（防泄密）
     - **最近告警事件**（type≠Normal，对象名匹配 release 前缀，最多 15 条）
2. 全部查询带 30s 超时与错误透传；helm 命令 20s 超时沿用既有 helmExec

**前端**（`frontend/src/views/HelmApps.vue`）
1. **表格信息增强**：Chart 拆成「Chart 名 / Chart 版本 / App 版本」三列；Release 列加「本地 Chart」标记（managed）；状态/更新时间列可排序；新增命名空间下拉筛选 + 状态下拉筛选；搜索扩展到 app 版本
2. **概览统计**：新增「其他状态（pending 等）」统计卡（橙色，非 0 高亮），5 卡布局
3. **详情抽屉重构为四 Tab**（72% 宽）：
   - 概览：描述式元信息表（首次/最后部署、chart/app 版本、操作描述、实例标签）+ 部署 NOTES 渲染
   - 关联资源：工作负载/Pod/Service/Ingress/PVC/配置/告警事件七张明细表，副本不足或重启>0 红黄高亮，无告警显示绿色正常态；Tab 上带资源总数 Badge
   - 用户 Values / Manifest：原有内容保留并加说明
4. 点击表格行即打开详情（操作按钮 stopPropagation 不受影响）；failed 状态行底色标红
5. Values/Manifest/overview 三路并行加载，抽屉打开即出数据

**涉及文件**：`backend/helm_manage.go`、`backend/main.go`、`frontend/src/views/HelmApps.vue`、`CHANGELOG.md`

**验证**：
- 后端 `go vet` 通过、`go build` 通过、`go test ./...` 全部通过（含既有 fusion/pod_monitor 用例）
- 前端 `npm run build` 构建成功（HelmApps chunk 27.56 kB / gzip 8.08 kB）
- 新路由 `overview` 注册于 `/api/helm/releases/:namespace/:name/overview`，随部署后线上验证

---

---

### ⑧ — feat: Helm 备份中心（Release 全关联信息可备份可追溯）

**背景**：用户提出「这块所有相关联的信息都要做到能备份，记录的必须详细些」——全景详情只能在线看，一旦误升级/误卸载/集群出事，没有一份离线的完整快照可回查。

**改动**：

**后端**（`backend/helm_backup.go` 新增 + `main.go` 路由）
1. `POST /api/helm/releases/:namespace/:name/backup`：单 Release 全量快照到 `/opt/helm-backups/<ns>/<name>/<时间戳>/`，一次保存 9 类关联信息：
   - `release.json`（helm list 元信息：chart/app 版本/rev/状态/更新时间）
   - `status.json`（helm status 全量对象：首次/最后部署、操作描述）
   - `values-user.yaml` / `values-all.yaml`（用户覆盖值 / 合并默认值后的完整值）
   - `manifest.yaml`（渲染出的全部 K8s 资源）
   - `notes.txt`（部署说明）
   - `history.json`（全部发布历史）
   - `resources.json`（client-go 实例标签关联资源：工作负载/Pod/Service/Ingress/PVC/配置/告警事件）
   - `app-values.yaml`（/opt/helm-charts/apps/<name>.yaml 本地 Chart values 源文件，存在才拷贝）
2. **backup-manifest.json 备份清单**：操作人/备份时间/helm 版本/chart 与 app 版本/rev/状态 + 每个文件的 **sha256 + 大小 + 数据来源**，单项采集失败记 skipped 不阻塞整体
3. `POST /api/helm/backup-all`：全量备份逐个 Release 顺序执行，返回逐项成功/失败明细
4. `GET /api/helm/backups`：按 release 分组列出全部快照（时间/rev/chart/状态/文件数/大小/操作人）
5. `GET /api/helm/backups/file?path=`：查看单个备份文件内容（≤4MB，路径强制限制在备份根目录内防穿越）
6. `GET /api/helm/backups/download?path=`：tar.gz 打包下载（单个快照或某 release 全部快照）
7. `DELETE /api/helm/backups`：删除快照（须输入 release 名二次确认）
8. 全部写操作经 recordAudit 留痕（操作人/对象/结果）

**前端**（`frontend/src/views/HelmApps.vue`）
1. 头部新增「备份中心」按钮打开抽屉；Release 行操作列新增「备份」按钮（带确认说明备份范围）
2. 备份中心抽屉：按 Release 分组表（备份数/最新备份+操作人/最新 rev/占用）+ 展开显示该 Release 全部快照明细
3. 快照详情二级抽屉：备份元信息 + 9 个文件 Tag 点开即看内容 + 整包 tar.gz 下载（fetch 带 Token 转 blob）
4. 「全量备份」按钮：确认后执行，结果弹窗逐行显示每个 Release 成功/失败与文件数
5. 删除走输入 release 名称二次确认

**涉及文件**：`backend/helm_backup.go`（新）、`backend/main.go`、`frontend/src/views/HelmApps.vue`、`CHANGELOG.md`

**验证**（线上实测）：
- 单 Release 备份（aiops/aiops-engine）：9 个文件全部落盘（values/manifest/notes/history/resources/app-values 全齐），清单含 sha256，operator=admin
- 备份列表：分组正确、文件数/大小/操作人齐全；manifest 文件在线查看正常
- tar.gz 下载：HTTP 200，tar -tzf 校验目录结构完整
- 全量备份：15 个 release 顺序执行约 4 分钟（前端 600s 超时覆盖）；单次实测期间远端网络链路中断导致响应未回收，服务器侧快照以备份目录为准核对

## 二、部署与验证操作步骤（可复现）

### 2.1 本地开发与自测

```bash
# 后端（需 Go 1.22+，本地 module 缓存即可离线编译）
cd k8s-manager/backend
go build -o k8s-manager.exe .
PORT=18099 KUBECONFIG=./config/kubeconfig ADMIN_PASSWORD=admin ./k8s-manager.exe

# 前端（Node 18+）
cd k8s-manager/frontend
npm install --registry=https://registry.npmmirror.com
npm run build          # 产物在 dist/
```

本地可用仓库内的 `backend/config/kubeconfig` 直连真实集群（192.0.2.10:16443）做接口级自测，无需部署。

### 2.2 部署上线

```bash
cd k8s-manager
git add -A && git commit -m "feat: xxx"
GIT_SSH_COMMAND='ssh -i "C:/Users/<用户名>/.ssh/<DEPLOY_KEY>" -o StrictHostKeyChecking=no' git push prod master
```

服务器钩子 `/srv/git/post-receive` 自动执行 6 步：
检出 → 编译 Go 后端 → 构建 Vue 前端 → 打包 release 目录（带时间戳 + commit）→ 原子切换 `/opt/k8s-manager/current` 软链 → 重启 systemd 并健康检查，**失败自动回滚到上一个 release**（保留最近 5 个版本）。

> 注意：`GIT_SSH_COMMAND` 中的 Windows 用户名路径含中文时，必须用正斜杠并加引号，否则 git 会把路径截断成 `C:Users王彦?.ssh/...` 导致公钥认证失败。

### 2.3 部署后验证

```bash
# 1) 健康检查
curl -s http://192.0.2.10:18080/api/health

# 2) 登录取 token
curl -s -X POST http://192.0.2.10:18080/api/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"admin"}'

# 3) 拓扑接口（观察节点数/边数/健康分布）
curl -s -H "Authorization: Bearer <token>" \
  "http://192.0.2.10:18080/api/topology?namespace=aiops" | jq '.health,.summary'

# 4) 运维详情接口
curl -s -H "Authorization: Bearer <token>" \
  "http://192.0.2.10:18080/api/topology/detail?kind=pod&namespace=aiops&name=aiops-engine-6f9c68d898-925vc"

# 5) WebSocket 实时推送（握手后应收到 type=topology 的首帧）
#    浏览器直接用 ws://host/api/topology/watch?namespace=xxx&token=<JWT>

# 6) 版本与状态核对
ssh -i ~/.ssh/<DEPLOY_KEY> root@192.0.2.10 \
  "cat /opt/k8s-manager/current/VERSION; systemctl is-active k8s-manager; \
   journalctl -u k8s-manager --since '5 minutes ago' --no-pager | grep topology-watch"
```

### 2.4 界面回归验证（无头浏览器截图法）

本机用 Edge 无头模式截图核对渲染效果，无需人工肉眼比对：

```powershell
# 1) 在 dist/ 放一个探针页：写入 token 后跳转到目标页面
#    probe.html: localStorage.setItem('k8m_token','<token>'); location.replace('/topology'+location.search)
# 2) 截图
& "C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe" `
  --headless=new --disable-gpu --hide-scrollbars --window-size=1680,1400 `
  --virtual-time-budget=16000 --screenshot="out.png" `
  "http://127.0.0.1:18099/probe.html?namespace=aiops"
# 3) 用读图能力核对渲染（列数、走线形态、图例、抽屉内容）
```

> 注意：`vite build` 会清空 `dist/`，探针页必须在构建完成后再放。

---

## 三、踩坑记录（避免重复踩）

| 现象 | 原因 | 处理 |
|---|---|---|
| 备份列表「大小」列显示 `root` | 按**固定位置**解析 `ls -lh` 的输出，字段数随时间格式/链接数变化而错位 | 不要解析 `ls` 文本；用 `os.ReadDir` 取字节数，或用 `find -printf` 取明确字段 |
| `git push` 报 `Permission denied (publickey)` | `GIT_SSH_COMMAND` 里 `$HOME` 展开后中文路径被 cmd 截断 | 用正斜杠 + 双引号写死完整路径：`ssh -i "C:/Users/<用户名>/.ssh/<DEPLOY_KEY>"` |
| Vue 文件中文全部变成乱码、构建报 `Element is missing end tag` | PowerShell 5.1 的 `Get-Content -Raw` / `Set-Content -Encoding UTF8` 往返会按 ANSI(GBK) 解读 UTF-8 源码，且双字节字符会吞掉后面的 ASCII（如 `<`） | 一律用 Edit 工具改源码；万不得已用 `git checkout -- <file>` 恢复后重做 |
| `?namespace=aiops` 打开后仍是全部命名空间 | `main.js` 里 `app.mount('#app')` 未等待 `router.isReady()`，首屏 `route.query` 可能为空 | `onMounted` 中 `await router.isReady()` 后再读 query，并加 `watch` 监听变化 |
| 无头截图是空白页 | `vite build` 清空了 `dist/`，探针页被删 | 构建完成后重新生成探针页再截图 |
| 部署后浏览器仍是旧页面 | 浏览器缓存了旧的 hashed 资源 | 强制刷新（Ctrl+F5），核对 `static/assets/Topology-*.js` 文件名是否更新 |

---

## 四、当前能力边界

- 全集群（207 资源 / 268 边）拓扑在 1.1s 内重建，可支撑秒级实时推送；更大规模需改为按命名空间分片推送
- WebSocket 鉴权走 query 参数（浏览器无法给 WebSocket 加请求头），仅适用于内网平台；生产化需换成短时票据或 Cookie
- 证书临期判定基于 Ingress 引用到的 Secret；未被引用的证书不纳入
- 节点详情需构建全集群拓扑来反查承载关系，1.2s 左右返回

---

## 五、后续计划（未实现）

- P1：资源操作下沉到拓扑图（右键菜单：重启/扩缩容/ cordon /查看日志）
- P1：拓扑图导出 PNG/SVG（当前只有 Markdown 架构说明）
- P2：多集群拓扑（kubeconfig context 切换）
- P2：拓扑历史快照与变更回放（基于 Informer 事件流）
- P2：备份保留策略支持按「总占用空间上限」（当前只按份数/天数）
