#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
echo '== Shell syntax =='
for f in install.sh upgrade.sh backup.sh restore.sh scripts/*.sh; do bash -n "$f"; done
echo '== Backend =='
(
  cd backend
  go mod verify
  go test -count=1 ./...
  go vet ./...
  # Build a temporary executable outside the repository; remove even on failure.
  binary_dir="$(mktemp -d)"
  trap 'rm -rf -- "$binary_dir"' EXIT
  go build -buildvcs=false -o "$binary_dir/domain-api" .
)
echo '== Frontend =='
(
  cd frontend
  npm ci --no-audit --no-fund
  npm run build
)
echo '== Checks passed =='
