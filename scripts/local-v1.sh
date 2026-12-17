#!/bin/sh
# From the repository root. Only 'prepare' uses the network; it mounts no source.
set -eu
image=golang:1.27.5@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb
mkdir -p .bin/mod .bin/cache .bin/out
# Native smoke uses an empty environment and the macOS sandbox. It never
# falls back to a direct execution if the sandbox or profile is unavailable.
case "${1:-}" in
  native|native-test)
    ulimit -c 0
    exec env -i PATH=/usr/bin:/bin "$(command -v python3)" -I -S scripts/local-v1-darwin.py "$@" </dev/null ;;
esac
if [ "${1:-}" = prepare ]; then
  docker pull "$image"
  exec docker run --rm --cap-drop ALL --security-opt no-new-privileges -e GOTOOLCHAIN=local -e HOME=/tmp/home \
    -v "$PWD/go.mod:/src/go.mod:ro" -v "$PWD/go.sum:/src/go.sum:ro" -v "$PWD/.bin/mod:/go/pkg/mod" -w /src "$image" \
    sh -ec 'go mod download; go mod verify' </dev/null
fi
commit=unknown
if command -v git >/dev/null 2>&1 && git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  head_sha=$(git rev-parse HEAD 2>/dev/null || true)
  case "$head_sha" in
    *[!0-9a-fA-F]*|'') ;;
    *) commit="$head_sha" ;;
  esac
fi
exec docker run --rm --pull=never --network none --cap-drop ALL --security-opt no-new-privileges \
  -e GOTOOLCHAIN=local -e GOPROXY=off -e HOME=/tmp/home -e GOCACHE=/cache -e PLANE_CLI_COMMIT="$commit" \
  -v "$PWD:/src:ro" -v "$PWD/.bin/mod:/go/pkg/mod:ro" -v "$PWD/.bin/cache:/cache" -v "$PWD/.bin/out:/out" \
  -w /src "$image" sh -ec '
    mkdir -m 700 /tmp/home
    build_one() {
      b_os=$1; b_arch=$2; b_mode=$3; b_out=$4
      if [ -n "$b_os" ] && [ -n "$b_arch" ]; then
        export GOOS="$b_os" GOARCH="$b_arch" CGO_ENABLED=0
      fi
      b_tags=local_readonly
      if [ "$b_mode" = rw ]; then
        b_tags=local_controlled
      fi
      go build -mod=readonly -tags "$b_tags" -ldflags "-X github.com/foae/plane-cli/v2/internal/cli.localOnly=$b_mode -X main.commit=$PLANE_CLI_COMMIT" -o "$b_out" ./cmd/plane-cli
    }
    case "$1" in
      build) build_one "" "" 1 /out/plane-cli ;;
      build-controlled) build_one "" "" rw /out/plane-cli-controlled ;;
      darwin|darwin-arm64) build_one darwin arm64 1 /out/plane-cli-darwin-arm64 ;;
      darwin-amd64) build_one darwin amd64 1 /out/plane-cli-darwin-amd64 ;;
      linux-arm64) build_one linux arm64 1 /out/plane-cli-linux-arm64 ;;
      linux-amd64) build_one linux amd64 1 /out/plane-cli-linux-amd64 ;;
      darwin-controlled|darwin-arm64-controlled) build_one darwin arm64 rw /out/plane-cli-controlled-darwin-arm64 ;;
      darwin-amd64-controlled) build_one darwin amd64 rw /out/plane-cli-controlled-darwin-amd64 ;;
      linux-arm64-controlled) build_one linux arm64 rw /out/plane-cli-controlled-linux-arm64 ;;
      linux-amd64-controlled) build_one linux amd64 rw /out/plane-cli-controlled-linux-amd64 ;;
      cross)
        : > /out/SHA256SUMS.readonly
        for b_os in darwin linux; do
          for b_arch in arm64 amd64; do
            out="/out/plane-cli-$b_os-$b_arch"
            build_one "$b_os" "$b_arch" 1 "$out"
            (cd /out && sha256sum "plane-cli-$b_os-$b_arch" >> /out/SHA256SUMS.readonly)
          done
        done ;;
      cross-controlled)
        : > /out/SHA256SUMS.controlled
        for b_os in darwin linux; do
          for b_arch in arm64 amd64; do
            out="/out/plane-cli-controlled-$b_os-$b_arch"
            build_one "$b_os" "$b_arch" rw "$out"
            (cd /out && sha256sum "plane-cli-controlled-$b_os-$b_arch" >> /out/SHA256SUMS.controlled)
          done
        done ;;
      test) go test -mod=readonly -count=1 -timeout=20m ./... ;;
      focused) go test -mod=readonly -count=1 -run "^(TestLocalV1|TestLocalPackagedSkill)" -v ./internal/cli ;;
      run) shift; export PLANE_CLI_TEST_LAUNCHER=1 PLANE_CLI_LOCAL_BASE_URL=http://127.0.0.1:8000 PLANE_CLI_LOCAL_WORKSPACE=demo PLANE_CLI_LOCAL_PROJECT=11111111-1111-4111-8111-111111111111; exec /out/plane-cli "$@" ;;
      *) echo "expected prepare/build/darwin(-arm64|-amd64)/linux-(arm64|amd64)/cross[-controlled]/test/focused/run/native/native-test" >&2; exit 2 ;;
    esac' sh "$@" </dev/null
