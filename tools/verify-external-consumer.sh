#!/usr/bin/env bash
set -euo pipefail

# Pin the caller-selected compiler before changing directory or defining helpers.
go_bin=$(type -P go || true)
if [[ -z $go_bin || ! -x $go_bin ]]; then
  echo 'could not resolve an executable go from PATH' >&2
  exit 2
fi
go_bin=$(cd -- "$(dirname -- "$go_bin")" && printf '%s/%s\n' "$PWD" "$(basename -- "$go_bin")")

repo_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
version=${1-v0.15.1}
if [[ $# -gt 1 || ! $version =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
  echo 'usage: tools/verify-external-consumer.sh [stable-version-vX.Y.Z]' >&2
  exit 2
fi

# Keep temporary data on the configured physical temp filesystem by default.
if [[ -n ${CONSUMER_EVIDENCE_DIR+x} ]]; then
  mkdir -p -- "$CONSUMER_EVIDENCE_DIR"
  tmp_base=$(cd -- "$CONSUMER_EVIDENCE_DIR" && pwd -P)
else
  tmp_base=${TMPDIR:-/tmp}
  mkdir -p -- "$tmp_base"
  tmp_base=$(cd -- "$tmp_base" && pwd -P)
fi
run_dir=$(mktemp -d "$tmp_base/cloudsigma-consumer.XXXXXXXX")
run_dir=$(cd -- "$run_dir" && pwd -P)
cleanup() {
  status=$?
  trap - EXIT
  if [[ ${KEEP_CONSUMER_SCRATCH:-0} != 1 ]]; then
    env -i PATH="$(dirname -- "$go_bin"):/usr/bin:/bin" HOME="$run_dir/home" GOPATH="$run_dir/gopath" \
      GOMODCACHE="$run_dir/modcache" GOCACHE="$run_dir/buildcache" TMPDIR="$run_dir/tmp" \
      GOENV=off GOWORK=off GOTOOLCHAIN=local GOVCS='*:off' GOPROXY=off GOSUMDB=sum.golang.org \
      GOFLAGS= GONOSUMDB= GOPRIVATE= GONOPROXY= CGO_ENABLED=0 "$go_bin" clean -modcache || status=1
    rm -rf -- "$run_dir" || status=1
  else
    echo "retained private scratch: $run_dir" >&2
  fi
  exit "$status"
}
trap cleanup EXIT
mkdir -p "$run_dir/home" "$run_dir/gopath" "$run_dir/modcache" "$run_dir/buildcache" "$run_dir/tmp" "$run_dir/consumer"
cd "$run_dir/consumer"

# Do not inherit the later offline phase from the caller.
offline=0
# Every Go operation uses the exact executable selected at entry and a clean environment.
go() {
  local proxy=https://proxy.golang.org
  [[ ${offline:-0} == 1 ]] && proxy=off
  env -i PATH="$(dirname -- "$go_bin"):/usr/bin:/bin" HOME="$run_dir/home" GOPATH="$run_dir/gopath" \
    GOMODCACHE="$run_dir/modcache" GOCACHE="$run_dir/buildcache" TMPDIR="$run_dir/tmp" \
    GOENV=off GOWORK=off GOTOOLCHAIN=local GOVCS='*:off' GOPROXY="$proxy" GOSUMDB=sum.golang.org \
    GOFLAGS= GONOSUMDB= GOPRIVATE= GONOPROXY= CGO_ENABLED=0 "$go_bin" "$@"
}
go_version=$(go version)
printf 'Go executable: %s\n%s\n' "$go_bin" "$go_version"
module=github.com/cloudsigma/cloudsigma-sdk-go
package="$module/cloudsigma"
cat > go.mod <<'EOF'
module example.com/cloudsigma-consumer-check

go 1.22
EOF

printf '== resolve exact published release %s ==\n' "$version"
go mod download -json "$module@$version" > "$run_dir/download.json"
python3 - "$run_dir/download.json" "$module" "$version" <<'PY'
import json, pathlib, sys
obj = json.loads(pathlib.Path(sys.argv[1]).read_text())
module, version = sys.argv[2:]
if obj.get("Path") != module or obj.get("Version") != version or not obj.get("Dir") or not obj.get("Sum") or obj.get("Error"):
    raise SystemExit(f"unexpected download metadata: {obj}")
PY
go get "$package@$version"
go list -m -json "$module" > "$run_dir/module.json"
python3 - "$run_dir/module.json" "$module" "$version" <<'PY'
import json, pathlib, sys
obj = json.loads(pathlib.Path(sys.argv[1]).read_text())
if obj.get("Path") != sys.argv[2] or obj.get("Version") != sys.argv[3]:
    raise SystemExit(f"selected module metadata mismatch: {obj}")
PY
if grep -Eq '^[[:space:]]*replace([[:space:]]|$)' go.mod; then
  echo 'unexpected go.mod replacement directive' >&2; exit 1
fi
printf '== module checksum and selected package ==\n'
go mod verify
go list -f '{{if and (eq .ImportPath "github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma") (eq .Module.Path "github.com/cloudsigma/cloudsigma-sdk-go") (eq .Module.Version "'"$version"'")}}OK{{else}}MISMATCH:{{.ImportPath}} {{.Module.Path}} {{.Module.Version}}{{end}}' "$package" | grep -qx OK

# README program is literal and build-only, in its own package directory.
mkdir -p cmd/readme smoke
python3 - "$repo_root/README.md" <<'PY'
import pathlib, re, sys
text = pathlib.Path(sys.argv[1]).read_text()
match = re.search(r"```go\n(.*?)\n```", text, re.S)
if not match:
    raise SystemExit("README has no Go example fence")
pathlib.Path("cmd/readme/main.go").write_text(match.group(1) + "\n")
PY
cat > smoke/smoke_test.go <<'EOF'
package main

import (
    "testing"
    "github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma"
)

func TestClientConstructionOffline(t *testing.T) {
    client := cloudsigma.NewClient(nil)
    if client == nil || client.Servers == nil {
        t.Fatal("SDK client or Servers service was not initialized")
    }
}
EOF
cat > smoke/main.go <<'EOF'
package main

import "github.com/cloudsigma/cloudsigma-sdk-go/cloudsigma"

func main() {
    client := cloudsigma.NewClient(nil)
    if client == nil || client.Servers == nil {
        panic("SDK client construction failed")
    }
}
EOF
printf '== offline README build and smoke test/run ==\n'
offline=1
go build -o "$run_dir/readme-example" ./cmd/readme
go test -count=1 ./smoke
go run ./smoke
printf 'PASS: %s@%s installed; literal README built; offline smoke test and run passed.\n' "$module" "$version"
