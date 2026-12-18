#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
umask 077
mkdir -p backups
f="backups/domain-manager-$(date +%Y%m%d-%H%M%S).sql.gz"
docker compose exec -T mysql sh -c 'exec mysqldump --single-transaction --quick --no-tablespaces -u root -p"$MYSQL_ROOT_PASSWORD" domain_manager' | gzip > "$f"
gzip -t "$f"
echo "数据库已备份：$f"
echo "另请离线备份 .env 中的 ENCRYPTION_KEY，否则无法解密 API Key。"
