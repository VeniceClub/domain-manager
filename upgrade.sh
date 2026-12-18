#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
[[ -f .env ]] || { echo "未发现原部署 .env；全新安装请使用 bash install.sh。"; exit 1; }
echo "请确认旧版任务已停止。备份前先停止 Web/API，不删除数据库卷。"
docker compose stop web api
trap 'echo "升级失败：旧数据和 .env 已保留，请查看 docker compose logs api；不要删除数据库卷。"' ERR
bash backup.sh
docker compose up -d --build --wait
docker compose ps
echo "V1.2.2 升级完成。请先使用仅查询任务验证注册商，再启用自动购买。"
