#!/usr/bin/env bash
# Execute from a restored source backup in an isolated directory, not the running store.
set -euo pipefail
cd "$(dirname "$0")/.."
: "${GOCACHE:?Set an isolated GOCACHE}"
: "${GOMODCACHE:?Set an isolated GOMODCACHE}"
export GOTOOLCHAIN=local GOMAXPROCS=2
export CGO_ENABLED=1
command -v "${CC:-cc}" >/dev/null || { echo 'A C compiler is required by the upstream SQLite tests; set CC to its executable.' >&2; exit 1; }
go version
go vet -p 1 ./...
go test -p 1 ./...
