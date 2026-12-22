#!/usr/bin/env bash
# ============================================================
# K8S 集群管理平台 - 一键启动脚本（Windows Git Bash / Linux / macOS）
# 前置：Go 1.22+、Node 18+（仅开发模式需要）
# ============================================================
set -e
BASE="$(cd "$(dirname "$0")" && pwd)"
MODE="${1:-prod}"

cd "$BASE/backend"

# 检查 kubeconfig
if [ ! -f config/kubeconfig ] && [ -z "$KUBECONFIG" ]; then
  echo "[ERROR] 缺少 config/kubeconfig，请先把集群 admin.conf 复制过来："
  echo "  scp root@<K8S_MASTER_IP>:/etc/kubernetes/admin.conf $BASE/backend/config/kubeconfig"
  echo "  或使用环境变量：export KUBECONFIG=/path/to/kubeconfig"
  exit 1
fi

# 编译
echo "[1/2] 编译后端..."
go build -o k8s-manager.exe .

if [ "$MODE" = "dev" ]; then
  echo "[2/2] 开发模式：启动后端(18080) + 前端 Vite(5173)"
  echo "  提示：前端开发时请确认 vite.config.js 的 proxy target 指向 18080"
  (PORT=18080 ./k8s-manager.exe > server.log 2>&1 &)
  echo "  后端 PID: $!  日志: backend/server.log"
  cd "$BASE/frontend"
  echo "  前端地址: http://localhost:5173"
  exec npm run dev
else
  # 生产模式：确保前端已构建并复制到 static
  if [ ! -f static/index.html ]; then
    echo "[2/2] 构建前端并集成到后端 static 目录..."
    cd "$BASE/frontend"
    [ -d node_modules ] || npm install --registry=https://registry.npmmirror.com
    npm run build
    mkdir -p "$BASE/backend/static"
    cp -r dist/* "$BASE/backend/static/"
    cd "$BASE/backend"
  else
    echo "[2/2] 前端已集成，跳过构建"
  fi
  PORT="${PORT:-8080}"
  echo ""
  echo "  平台已就绪！访问 http://localhost:$PORT"
  echo "  管理员账号：ADMIN_USER（默认 admin）；密码：ADMIN_PASSWORD（未设置时自动生成随机密码并打印在启动日志）"
  echo "  按 Ctrl+C 停止"
  exec env PORT="$PORT" ./k8s-manager.exe
fi
