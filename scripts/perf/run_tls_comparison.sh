#!/usr/bin/env bash
# Exercise the same embedded binary twice with only the HTTP/2 policy changed.
set -euo pipefail
cd "$(dirname "$0")/../.."

tmp="$(mktemp -d)"
pids=()
cleanup() {
  for pid in "${pids[@]}"; do kill "$pid" 2>/dev/null || true; done
  wait || true
  rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

start_server() {
  local name="$1" port="$2" h2="$3" pid
  local id="openbyte-$$-$name"
  env -i BIND_ADDRESS=127.0.0.1 PORT="$port" TLS_AUTO_GEN=true HTTP2_ENABLED="$h2" \
    DATA_DIR="$tmp/$name" SERVER_NAME="$id" ./bin/openbyte >"$tmp/$name.log" 2>&1 &
  pid=$!
  pids+=("$pid")
  # A service already on the port must never be measured as our binary.
  for ((i=0; i<100; i++)); do
    kill -0 "$pid" 2>/dev/null || break
    if curl --noproxy '*' -ksf --max-time 1 "https://127.0.0.1:$port/api/v1/ping?meta=1" |
        grep -Fq "\"$id\""; then
      return
    fi
    sleep 0.1
  done
  cat "$tmp/$name.log" >&2
  echo "Could not start $name on 127.0.0.1:$port" >&2
  exit 1
}

start_server h1 8445 false
start_server h2 8444 true
H1_URL=https://127.0.0.1:8445/ H2_URL=https://127.0.0.1:8444/ \
  IGNORE_HTTPS_ERRORS=1 node scripts/perf/browser_throughput.mjs compare-tls
