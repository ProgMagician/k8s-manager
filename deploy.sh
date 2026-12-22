#!/usr/bin/env bash
# ============================================================
# K8s Manager — 一键推送到自有部署仓库（触发服务器端构建部署）
#
# 用法：
#   DEPLOY_REMOTE=prod DEPLOY_KEY=~/.ssh/<DEPLOY_KEY> bash deploy.sh "提交说明"
#
# 环境变量：
#   DEPLOY_REMOTE  Git remote 名称，默认 prod
#   DEPLOY_BRANCH  推送分支，默认 master
#   DEPLOY_KEY     部署私钥路径，默认 ~/.ssh/<DEPLOY_KEY>
#   DEPLOY_HOST    部署主机地址（仅用于提示，不含真实凭据）
# ============================================================
set -e

cd "$(dirname "$0")"
MSG="${1:-update: $(date '+%Y-%m-%d %H:%M:%S')}"
REMOTE="${DEPLOY_REMOTE:-prod}"
BRANCH="${DEPLOY_BRANCH:-master}"
SSH_KEY="${DEPLOY_KEY:-$HOME/.ssh/<DEPLOY_KEY>}"
HOST="${DEPLOY_HOST:-<DEPLOY_HOST>}"

echo ">>> [1/3] 提交本地改动: $MSG"
git add -A
if git diff --cached --quiet; then
  echo "    没有改动需要提交"
else
  git commit -m "$MSG"
fi

echo ">>> [2/3] 推送到 $REMOTE/$BRANCH（触发自动构建部署）..."
GIT_SSH_COMMAND="ssh -i $SSH_KEY -o IdentitiesOnly=yes" git push "$REMOTE" "$BRANCH"

echo ">>> [3/3] 部署已触发"
echo "    实时日志: ssh -i $SSH_KEY root@$HOST 'tail -f /var/log/k8s-manager-deploy.log'"
echo "完成 ✓"
