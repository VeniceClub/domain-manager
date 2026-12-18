#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
[[ $# -eq 2 && "$2" == "--confirm" && -f "$1" ]] || { echo "警告：还原可能覆盖现有表。用法：bash restore.sh backups/xxx.sql.gz --confirm"; exit 1; }
gzip -t "$1"
bash backup.sh
docker compose stop api web
trap 'echo "还原中断：保持应用停止，请检查数据库后手动启动。"' ERR
gzip -dc "$1" | docker compose exec -T mysql sh -c 'exec mysql -u root -p"$MYSQL_ROOT_PASSWORD" domain_manager'
docker compose up -d --wait
