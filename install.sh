#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
umask 077
command -v docker >/dev/null || { echo "请先安装 Docker Engine 和 Docker Compose v2：https://docs.docker.com/engine/install/"; exit 1; }
docker compose version >/dev/null || { echo "需要 Docker Compose v2"; exit 1; }
docker info >/dev/null || { echo "Docker 服务未运行或当前用户没有权限"; exit 1; }
command -v openssl >/dev/null || { echo "请安装 openssl"; exit 1; }
demo=false
bind="127.0.0.1"
while (( $# )); do
  case "$1" in
    --demo) demo=true;;
    --public) bind="0.0.0.0";;
    *) echo "用法：bash install.sh [--demo] [--public]"; exit 1;;
  esac
  shift
done
if [[ ! -e .env ]]; then
  cat > .env <<ENV
ADMIN_USERNAME=admin
ADMIN_PASSWORD=$(openssl rand -hex 18)
DB_PASSWORD=$(openssl rand -hex 24)
MYSQL_ROOT_PASSWORD=$(openssl rand -hex 24)
ENCRYPTION_KEY=$(openssl rand -base64 32)
BIND_ADDRESS=$bind
WEB_PORT=8080
TZ=Asia/Shanghai
ALLOW_REAL_PURCHASE=false
DEMO_MODE=$demo
COOKIE_SECURE=false
ENV
  chmod 600 .env
  echo "已生成随机初始密码和加密密钥（.env）。请安全保存，勿上传 Git。"
else
  echo "保留已有 .env（启动参数不覆盖现有配置）。"
fi
docker compose config --quiet
docker compose up -d --build --wait
echo
echo "Domain Manager 已启动"
grep -E '^(BIND_ADDRESS|WEB_PORT|ADMIN_USERNAME|DEMO_MODE|ALLOW_REAL_PURCHASE)=' .env
echo "登录密码：grep '^ADMIN_PASSWORD=' .env（仅首次初始化有效）"
echo "本地浏览器访问 http://127.0.0.1:$(sed -n 's/^WEB_PORT=//p' .env)"
echo "远程部署建议通过 SSH 隧道或 HTTPS 反向代理访问。"
docker compose ps
