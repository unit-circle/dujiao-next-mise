#!/usr/bin/env bash
# Fullstack build from locked dependencies; also used by the release hook.
set -euo pipefail
source_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
cd "$source_root"
release_version=v1.6.1+mise.14
output_directory="$source_root/dist/builds"
skip_tests=false
installed_dependencies=false
prepare_only=false
while (($#)); do
  case "$1" in
    --version|--output)
      (($# >= 2)) || { echo "Missing value for $1" >&2; exit 2; }
      if [[ "$1" == --version ]]; then release_version=$2; else output_directory=$2; fi
      shift 2 ;;
    --skip-tests) skip_tests=true; shift ;;
    --use-installed-dependencies) installed_dependencies=true; shift ;;
    --prepare-only) prepare_only=true; shift ;;
    --help)
      echo 'Usage: bash scripts/mise-build.sh [--version v1.6.1+mise.14] [--output DIR] [--skip-tests] [--use-installed-dependencies] [--prepare-only]'
      echo 'Tools: Go 1.26.5, Node.js 24, pnpm 10.34.3; C compiler for Go tests.'
      echo 'Optional executable paths: MISE_GO, MISE_NODE, MISE_PNPM (native pnpm or pnpm.cjs).'
      exit 0 ;;
    *) echo "Unknown argument: $1" >&2; exit 2 ;;
  esac
done
[[ "$release_version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+\+mise\.[0-9]+$ ]] || { echo 'Invalid Mise release version.' >&2; exit 2; }
go_command=${MISE_GO:-go}
node_command=${MISE_NODE:-node}
pnpm_command=${MISE_PNPM:-pnpm}
pnpm_args=()
case "$pnpm_command" in
  *.js|*.cjs|*.mjs) pnpm_args=("$pnpm_command"); pnpm_command=$node_command ;;
esac
export GOTOOLCHAIN=local
[[ "$("$go_command" version)" == 'go version go1.26.5 '* ]] || { echo 'Go 1.26.5 is required.' >&2; exit 1; }
[[ "$("$node_command" --version)" == v24.* ]] || { echo 'Node.js 24 is required.' >&2; exit 1; }
[[ "$("$pnpm_command" "${pnpm_args[@]}" --version)" == 10.34.3 ]] || { echo 'pnpm 10.34.3 is required.' >&2; exit 1; }
export GOCACHE="${GOCACHE:-$source_root/.cache/go-build}"
export GOMODCACHE="${GOMODCACHE:-$source_root/.cache/go-mod}"
GOOS=$("$go_command" env GOHOSTOS)
GOARCH=$("$go_command" env GOHOSTARCH)
export GOOS GOARCH
if ! "$installed_dependencies"; then "$go_command" mod download; fi
"$go_command" mod verify
if ! "$skip_tests"; then
  command -v "${CC:-cc}" >/dev/null || { echo 'A C compiler is required for the SQLite integration tests.' >&2; exit 1; }
  CGO_ENABLED=1 "$go_command" vet ./...
  CGO_ENABLED=1 "$go_command" test ./...
fi
for frontend in admin user; do
  (
    cd "frontend/$frontend"
    if ! "$installed_dependencies"; then
      "$pnpm_command" "${pnpm_args[@]}" install --frozen-lockfile --store-dir "$source_root/.cache/pnpm-store"
    fi
    if ! "$skip_tests"; then "$pnpm_command" "${pnpm_args[@]}" run test; fi
    if [[ "$frontend" == admin ]]; then export VITE_FULLSTACK=1; else unset VITE_FULLSTACK; fi
    "$pnpm_command" "${pnpm_args[@]}" run build
  )
  target="$source_root/internal/web/dist/$frontend"
  [[ "$target" == "$source_root/internal/web/dist/admin" || "$target" == "$source_root/internal/web/dist/user" ]] || exit 1
  [[ ! -L "$source_root/internal" && ! -L "$source_root/internal/web" && ! -L "$source_root/internal/web/dist" && ! -L "$target" ]] || { echo 'Refusing a symlinked generated-asset directory.' >&2; exit 1; }
  rm -rf -- "$target"
  mkdir -p -- "$target"
  cp -R -- "$source_root/frontend/$frontend/dist/." "$target/"
done
if "$prepare_only"; then
  printf 'Fullstack assets prepared; tests_skipped=%s\n' "$skip_tests"
  exit 0
fi
mkdir -p -- "$output_directory"
output_directory=$(cd -- "$output_directory" && pwd -P)
release_directory=$(mktemp -d "$output_directory/build-$(date -u +%Y%m%dT%H%M%SZ)-XXXXXX")
binary="$release_directory/dujiao-next-linux-amd64"
GOOS=linux GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0 "$go_command" build -mod=readonly -trimpath -buildvcs=false -tags release,fullstack \
  -ldflags "-X github.com/dujiao-next/internal/version.Version=$release_version -X github.com/dujiao-next/internal/version.BuildType=source" \
  -o "$binary" ./cmd/server
(cd -- "$release_directory" && sha256sum dujiao-next-linux-amd64 > SHA256SUMS)
printf 'release=%s\ntests_skipped=%s\n' "$release_directory" "$skip_tests"
