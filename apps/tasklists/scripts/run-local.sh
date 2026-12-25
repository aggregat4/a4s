#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)

cd "$ROOT_DIR/client"
pnpm run build

cd "$ROOT_DIR/server"
export TASKLISTS_DB_PATH=${TASKLISTS_DB_PATH:-"$ROOT_DIR/server/data.db"}
export TASKLISTS_STATIC_DIR=${TASKLISTS_STATIC_DIR:-"$ROOT_DIR/client/dist"}
export PORT=${PORT:-8080}
export TASKLISTS_AUTH_MODE=${TASKLISTS_AUTH_MODE:-dev}

go run ./cmd/server
