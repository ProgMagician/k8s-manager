# CI/CD 自动部署说明

> 介绍一种「Git Push 即自动构建部署」的参考实现：使用自建裸仓库 + `post-receive` hook，配合**版本目录与 `current` 软链原子切换**、健康检查失败自动回滚。所有主机、路径与凭据均为占位符，请按实际环境替换。

---

## 一、流程总览

```text
本地 git push (master)
        │
        ▼
部署服务器裸仓库 /srv/git/<REPO>.git
        │  post-receive hook 自动触发
        ▼
  ① git archive 导出代码到 /srv/build/<REPO>
  ② CGO_ENABLED=0 go build 编译后端
  ③ npm ci + npm run build 构建前端
  ④ 组装为 /opt/k8s-manager-releases/release-<时间>-<commit>/
  ⑤ 原子切换 /opt/k8s-manager/current 软链
  ⑥ systemctl restart k8s-manager + /api/health 健康检查
        │
        ├─ 成功 → 保留最近 5 个版本，清理更旧的
        └─ 失败 → 切回上一个版本并重启
```

### 关键设计

| 设计 | 说明 |
|---|---|
| 原子切换 | `current` 是指向完整版本目录的软链，切换瞬间完成，避免替换文件时的半新半旧状态 |
| 自动回滚 | 健康检查失败自动切回上一版本并重启 |
| 凭证隔离 | kubeconfig 与环境变量文件置于运行目录之外，从不进入 Git |
| 版本保留 | 最多保留 5 个历史版本，便于快速回滚 |
| 构建可复现 | 后端静态链接、前端 `npm ci` 按 lock 文件安装 |

---

## 二、日常更新

在项目根目录执行：

```bash
DEPLOY_REMOTE=prod \
DEPLOY_KEY=~/.ssh/<DEPLOY_KEY> \
DEPLOY_HOST=<DEPLOY_HOST> \
bash deploy.sh "本次更新说明"
```

等价于手动执行：

```bash
git add -A
git commit -m "本次更新说明"
GIT_SSH_COMMAND="ssh -i ~/.ssh/<DEPLOY_KEY> -o IdentitiesOnly=yes" git push prod master
```

推送后由服务器端 hook 自动完成构建与切换，可实时查看部署日志：

```bash
ssh -i ~/.ssh/<DEPLOY_KEY> root@<DEPLOY_HOST> 'tail -f /var/log/k8s-manager-deploy.log'
```

---

## 三、服务器端 post-receive hook 参考

`/srv/git/<REPO>.git/hooks/post-receive`：

```bash
#!/usr/bin/env bash
set -euo pipefail

REPO=/srv/git/<REPO>.git
BUILD=/srv/build/<REPO>
RELEASES=/opt/k8s-manager-releases
CURRENT=/opt/k8s-manager/current
LOG=/var/log/k8s-manager-deploy.log

export PATH=/usr/local/go/bin:/usr/local/node/bin:$PATH

read -r oldrev newrev ref
[ "$ref" = "refs/heads/master" ] || exit 0

TS=$(date +%Y%m%d-%H%M%S)
SHORT=$(echo "$newrev" | cut -c1-7)
REL="$RELEASES/release-$TS-$SHORT"

{
  echo "=== 开始部署 $TS ($SHORT) ==="
  rm -rf "$BUILD" && mkdir -p "$BUILD"
  git --git-dir="$REPO" archive "$newrev" | tar -x -C "$BUILD"

  mkdir -p "$REL"
  (cd "$BUILD/backend" && CGO_ENABLED=0 go build -trimpath -o "$REL/k8s-manager-server" .)
  (cd "$BUILD/frontend" && npm ci && npm run build)
  cp -r "$BUILD/frontend/dist" "$REL/static"
  cp -r "$BUILD/backend/config" "$REL/config"
  cp "$BUILD/start.sh" "$BUILD/deploy.sh" "$REL/" || true
  echo "$SHORT" > "$REL/VERSION"

  PREV=$(readlink -f "$CURRENT" || true)
  ln -sfn "$REL" "$CURRENT"
  systemctl restart k8s-manager

  for i in $(seq 1 30); do
    if curl -fsS http://127.0.0.1:<APP_PORT>/api/health >/dev/null; then
      echo "健康检查通过"
      break
    fi
    sleep 2
    if [ "$i" = "30" ]; then
      echo "健康检查失败，回滚到 $PREV"
      [ -n "$PREV" ] && ln -sfn "$PREV" "$CURRENT"
      systemctl restart k8s-manager
      exit 1
    fi
  done

  # 保留最近 5 个版本
  ls -1dt "$RELEASES"/release-* | tail -n +6 | xargs -r rm -rf
  echo "=== 部署完成 ==="
} >> "$LOG" 2>&1
```

> hook 需具备可执行权限：`chmod +x /srv/git/<REPO>.git/hooks/post-receive`；`systemd` 服务定义见 [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md#52-systemd-单元)。

---

## 四、常用运维命令

```bash
# 登录部署机
ssh -i ~/.ssh/<DEPLOY_KEY> root@<DEPLOY_HOST>

# 服务状态与日志
systemctl status k8s-manager
journalctl -u k8s-manager -f
tail -f /var/log/k8s-manager-deploy.log

# 版本查看
ls -1dt /opt/k8s-manager-releases/release-*
cat /opt/k8s-manager/current/VERSION

# 重启与健康检查
systemctl restart k8s-manager
curl -s http://127.0.0.1:<APP_PORT>/api/health
```

---

## 五、回滚

```bash
# 回滚到上一版本（按版本目录时间倒序取第二个）
PREV=$(ls -1dt /opt/k8s-manager-releases/release-* | sed -n '2p')
ln -sfn "$PREV" /opt/k8s-manager/current
systemctl restart k8s-manager
curl -s http://127.0.0.1:<APP_PORT>/api/health
```

若部署机已封装 `k8s-manager-rollback` 脚本，也可直接执行 `k8s-manager-rollback [release-<时间>-<commit>]`。

---

## 六、服务器端目录与依赖

| 路径 | 用途 |
|---|---|
| `/srv/git/<REPO>.git` | 裸 Git 仓库（接收 push） |
| `/srv/git/<REPO>.git/hooks/post-receive` | 自动部署钩子 |
| `/srv/build/<REPO>` | 构建工作目录 |
| `/opt/k8s-manager/current` | 当前运行版本（软链） |
| `/opt/k8s-manager-releases/` | 历史版本（最多 5 个） |
| `/opt/k8s-manager/k8s-manager.env` | 环境变量文件（含凭据，权限 600，不进 Git） |
| `/etc/systemd/system/k8s-manager.service` | systemd 服务定义 |
| `/var/log/k8s-manager-deploy.log` | 部署日志 |

环境依赖：Go 1.22+、Node.js 18+、Git、systemd。在 CentOS 7（GLIBC 2.17）上需使用 glibc-217 兼容版 Node 二进制（官方构建要求 GLIBC ≥ 2.28）。

---

## 相关文档

- [部署手册](docs/DEPLOYMENT.md)
- [系统架构](docs/ARCHITECTURE.md)
- [安全模型](docs/SECURITY.md)
