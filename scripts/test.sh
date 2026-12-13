#!/usr/bin/env bash
# Runs the full backend + frontend test suite, mirroring CI
# (.github/workflows/ci.yml). Fails fast on the first failing step.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

echo "==> go vet"
go vet ./...

echo "==> go build"
go build ./...

echo "==> go test -race ./..."
go test -race ./...

echo "==> frontend lint"
(cd dashboard/nextjs && npx next lint)

echo "==> frontend tests"
(cd dashboard/nextjs && npx vitest run)

echo "==> frontend build"
(cd dashboard/nextjs && npm run build)

echo
echo "All checks passed."
