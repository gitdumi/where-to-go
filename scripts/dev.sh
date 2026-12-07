#!/usr/bin/env bash
# Runs the server in development mode and restarts it when Go code or the
# config changes. Templates and CSS are read from disk on every request (-dev),
# so those edits show on a page reload without a restart.
set -u
cd "$(dirname "$0")/.."

CONFIG="${CONFIG:-config.yaml}"
BIN="bin/bucharest-events"
PID=""

# Fingerprint of everything that should trigger a restart.
snapshot() {
  find cmd internal -type f -name '*.go' -exec cksum {} + 2>/dev/null
  cksum "$CONFIG" 2>/dev/null
}

stop() {
  if [ -n "$PID" ]; then
    kill "$PID" 2>/dev/null
    wait "$PID" 2>/dev/null
    PID=""
  fi
}

start() {
  echo "==> building"
  if go build -o "$BIN" ./cmd/bucharest-events; then
    "$BIN" -config "$CONFIG" -dev &
    PID=$!
  else
    echo "==> build failed; waiting for the next change"
  fi
}

# Rebuild the CSS whenever a template or the stylesheet source changes.
npx @tailwindcss/cli -i internal/web/src/app.css -o internal/web/static/app.css --watch >/dev/null 2>&1 &
CSS_PID=$!

trap 'stop; kill $CSS_PID 2>/dev/null; exit 0' INT TERM

last=""
while true; do
  now="$(snapshot | cksum)"
  if [ "$now" != "$last" ]; then
    last="$now"
    stop
    start
  fi
  sleep 1
done
