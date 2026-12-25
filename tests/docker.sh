#!/usr/bin/env bash
# @@License : WTFPL
set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PROJECT_ROOT=$(git -C "$SCRIPT_DIR" rev-parse --show-toplevel)
REMOTE_URL=$(git -C "$PROJECT_ROOT" remote get-url origin 2>/dev/null || true)
REMOTE_PATH=${REMOTE_URL#*://}
if [[ "$REMOTE_URL" == *:* && "$REMOTE_URL" != *://* ]]; then REMOTE_PATH=${REMOTE_URL#*:}; fi
REMOTE_PATH=${REMOTE_PATH%.git}
PROJECT_NAME=$(basename "${REMOTE_PATH:-$PROJECT_ROOT}")
PROJECT_ORG=$(basename "$(dirname "${REMOTE_PATH:-$PROJECT_ROOT}")")
INTERNAL_NAME=${INTERNAL_NAME:-$PROJECT_NAME}
PROJECT_TMP_DIR="${TMPDIR:-$HOME/.local/tmp}/$PROJECT_ORG/$INTERNAL_NAME"
RUNS_DIR="$PROJECT_TMP_DIR/runs"
mkdir -p "$RUNS_DIR" "$PROJECT_TMP_DIR/go/bin" "$PROJECT_TMP_DIR/go/mod" "$PROJECT_TMP_DIR/go/build"
TEST_DIR=$(mktemp -d "$RUNS_DIR/docker-XXXXXXXX")
chmod 700 "$TEST_DIR"
SUFFIX=${TEST_DIR##*-}
PORT=$((64000 + RANDOM % 1000))
VOLUME_DIR="$TEST_DIR/volumes"
ARTIFACT_DIR="$TEST_DIR/artifacts"
BIN_DIR="$PROJECT_TMP_DIR/go/bin"
mkdir -p "$VOLUME_DIR/config" "$VOLUME_DIR/data" "$ARTIFACT_DIR"
chmod 700 "$VOLUME_DIR" "$ARTIFACT_DIR"
# The service drops privileges after startup, so it must traverse the mounted roots.
chmod 711 "$VOLUME_DIR/config" "$VOLUME_DIR/data"

cleanup() {
  status=$?
  if [[ -n "${CONTAINER_NAME:-}" ]]; then docker rm --force "$CONTAINER_NAME" >/dev/null 2>&1 || true; fi
  rm -r -- "$TEST_DIR"
  return "$status"
}
trap cleanup EXIT INT TERM

cd "$PROJECT_ROOT"
GO_CACHE=${GO_CACHE:-$PROJECT_TMP_DIR/go/mod}
GO_BUILD=${GO_BUILD:-$PROJECT_TMP_DIR/go/build}
VERSION=${VERSION:-$(if [[ -r "$PROJECT_ROOT/release.txt" ]]; then tr -d '[:space:]' <"$PROJECT_ROOT/release.txt"; fi)}
VERSION=${VERSION:-$(git -C "$PROJECT_ROOT" rev-parse --short=7 HEAD)}
COMMIT_ID=$(git -C "$PROJECT_ROOT" rev-parse --short=7 HEAD)
BUILD_EPOCH=$(date -u +%s)
OFFICIAL_SITE=${OFFICIAL_SITE:-$(if [[ -r "$PROJECT_ROOT/site.txt" ]]; then cat "$PROJECT_ROOT/site.txt"; fi)}
export COMMIT_ID BUILD_EPOCH
mkdir -p "$GO_CACHE" "$GO_BUILD" "$BIN_DIR"
echo '=== Building server and client into project-scoped temp storage ==='
# These variables expand in the toolchain container, not in the host shell.
# shellcheck disable=SC2016
timeout -k 30 "${DOCKER_TIMEOUT:-3600}" docker run --rm --no-healthcheck \
  --name "$PROJECT_NAME-$SUFFIX" --memory=4g --cpus=2 --cpu-shares=256 \
  -v "$PROJECT_ROOT:/app" -v "$GO_CACHE:/usr/local/share/go/pkg/mod" \
  -v "$GO_BUILD:/usr/local/share/go/cache" -v "$BIN_DIR:/build" -w /app \
  -e GOMODCACHE=/usr/local/share/go/pkg/mod -e GOCACHE=/usr/local/share/go/cache \
  -e CGO_ENABLED=0 -e GOFLAGS=-buildvcs=false \
  -e PROJECT_NAME="$PROJECT_NAME" -e INTERNAL_NAME="$INTERNAL_NAME" \
  -e VERSION="$VERSION" -e COMMIT_ID="$COMMIT_ID" -e BUILD_EPOCH="$BUILD_EPOCH" \
  -e OFFICIAL_SITE="$OFFICIAL_SITE" casjaysdev/go:latest sh -ec '
    DEBUG_LDFLAGS="-X main.ProjectName=$PROJECT_NAME -X main.internalName=$INTERNAL_NAME -X main.Version=$VERSION -X main.CommitID=$COMMIT_ID -X main.BuildEpoch=$BUILD_EPOCH -X main.OfficialSite=$OFFICIAL_SITE"
    go build -buildvcs=false -gcflags "all=-N -l" -ldflags "$DEBUG_LDFLAGS" -o "/build/$PROJECT_NAME" ./src
    go build -buildvcs=false -gcflags "all=-N -l" -ldflags "$DEBUG_LDFLAGS" -o "/build/$PROJECT_NAME-cli" ./src/client
  '

echo '=== Running binary validation in Alpine ==='
CONTAINER_NAME="$PROJECT_NAME-$SUFFIX"
# This script runs inside Alpine and uses only variables passed with docker run -e.
# shellcheck disable=SC2016
timeout -k 30 "${DOCKER_TIMEOUT:-3600}" docker run --rm --no-healthcheck --name "$CONTAINER_NAME" \
  --memory=4g --cpus=2 --cpu-shares=256 --user 0:0 \
  -v "$BIN_DIR:/app:ro" -v "$VOLUME_DIR/config:/config" -v "$VOLUME_DIR/data:/data" \
  -v "$TEST_DIR:/project-tmp/runs/$SUFFIX" -v "$ARTIFACT_DIR:/artifacts" \
  -e CITYLIST_BASE_URL="http://127.0.0.1:$PORT" -e CITYLIST_PORT="$PORT" \
  -e PROJECT_ORG="$PROJECT_ORG" -e INTERNAL_NAME="$INTERNAL_NAME" \
  -e TMPDIR="/project-tmp/runs/$SUFFIX/tmp" \
  -e TOR_WAIT="${TOR_WAIT:-180}" -e I2P_WAIT="${I2P_WAIT:-600}" -e REQUIRE_OVERLAY="${REQUIRE_OVERLAY:-0}" \
  alpine:latest sh -ec '
    apk add --no-cache curl bash file jq tor i2pd tzdata ca-certificates >/dev/null
    FAILURES=0
    fail() { echo "FAIL: $*" >&2; FAILURES=$((FAILURES + 1)); }
    pass() { echo "PASS: $*"; }
    status() { curl -q -LSs -o /dev/null -w "%{http_code}" "$1"; }
    mkdir -p "$TMPDIR"
    TEST_TMP=$(mktemp -d "$TMPDIR/test-XXXXXXXX")
    chmod 700 "$TEST_TMP"
    SERVER_PID=
    cleanup_test() {
      if [ -n "$SERVER_PID" ]; then kill "$SERVER_PID" 2>/dev/null || true; wait "$SERVER_PID" 2>/dev/null || true; fi
      rm -r -- "$TEST_TMP"
    }
    trap cleanup_test EXIT INT TERM
    BASE="$CITYLIST_BASE_URL"
    CONFIG_DIR=/config/citylist DATA_DIR=/data/citylist MODE=development PORT="$CITYLIST_PORT" \
      /app/citylist --address "[::]" --port "$CITYLIST_PORT" > /artifacts/server.log 2>&1 &
    SERVER_PID=$!
    READY=false
    for _ in $(seq 1 90); do
      if curl -q -LSsf --max-time 5 "$BASE/server/healthz" > /artifacts/health.json 2>/dev/null; then READY=true; break; fi
      sleep 2
    done
    if [ "$READY" != true ]; then fail "server did not become ready"; exit 1; fi

    echo "=== Binary metadata and rename checks ==="
    /app/citylist --version
    /app/citylist --help
    file /app/citylist
    cp /app/citylist "$TEST_TMP/renamed-server" && chmod +x "$TEST_TMP/renamed-server"
    "$TEST_TMP/renamed-server" --help 2>&1 | grep renamed-server >/dev/null || fail "server binary rename"
    /app/citylist-cli --version
    /app/citylist-cli --help
    cp /app/citylist-cli "$TEST_TMP/renamed-cli" && chmod +x "$TEST_TMP/renamed-cli"
    "$TEST_TMP/renamed-cli" --help 2>&1 | grep renamed-cli >/dev/null || fail "CLI binary rename"

    echo "=== Public API and content negotiation ==="
    for path in / /search /coordinates /server/about /server/help /server/help/mcp /server/contact \
      /server/security /server/security/policy /server/security/thanks /server/privacy /server/dpo \
      /server/terms /server/preferences /server/preferences/sync /server/preferences/tokens \
      /server/docs/swagger /server/docs/graphql /server/healthz /api/v1/ /api/v1/cities/search?q=London \
      /api/v1/cities/2643743 /api/v1/cities/country/GB \
      "/api/v1/cities/coordinates?latitude=51.5072&longitude=-0.1276" \
      "/api/v1/cities/nearby?lat=51.5072&lon=-0.1276&radius=25" \
      /api/v1/zipcodes/10001 "/api/v1/zipcodes/search?q=New%20York" /api/v1/zipcodes/state/NY \
      "/api/v1/zipcodes/nearby?lat=40.7128&lon=-74.0060&radius_km=25" /api/v1/random /api/v1/stats \
      /api/v1/count /api/v1/server/about /api/v1/server/help /api/v1/server/preferences \
      /api/v1/server/preferences/sync /api/v1/server/healthz /api/v1/server/swagger \
      /locales/en.json /static/css/common.css /manifest.json /sw.js /robots.txt \
      /.well-known/security.txt /.well-known/llms.txt /llms.txt; do
      code=$(status "$BASE$path")
      [ "$code" = 200 ] || fail "GET $path returned $code"
    done
    for path in /api/v1/server/healthz /api/v1/server/healthz.txt /api/v1/cities/search.txt?q=London /api/v1/stats.txt; do
      code=$(status "$BASE$path")
      [ "$code" = 200 ] || fail "GET $path returned $code"
    done
    curl -q -LSsf -H "Accept: application/json" "$BASE/server/healthz" | jq -e .status >/dev/null || fail "health JSON negotiation"
    curl -q -LSsf -H "Accept: text/plain" "$BASE/server/healthz" | grep -i status >/dev/null || fail "health text negotiation"
    curl -q -LSsf -H "Accept: text/html" "$BASE/search" | grep -i "<html" >/dev/null || fail "browser HTML negotiation"
    curl -q -LSsf "$BASE/api/v1/server/swagger" | jq -e .openapi >/dev/null || fail "OpenAPI JSON route"
    curl -q -LSsf "$BASE/api/v1/server/graphql?query=%7B%20cities%28limit%3A%201%29%20%7B%20cities%20%7B%20name%20%7D%20%7D%20%7D" \
      | jq -e .data.cities.cities[0].name >/dev/null || fail "versioned GraphQL GET query"
    curl -q -LSsf "$BASE/api/graphql?query=%7B%20cities%28limit%3A%201%29%20%7B%20cities%20%7B%20name%20%7D%20%7D%20%7D" \
      | jq -e .data.cities.cities[0].name >/dev/null || fail "GraphQL alias GET query"
    GRAPHQL_EMPTY_STATUS=$(curl -q -LSs -D "$ARTIFACT_DIR/graphql-empty.headers" -o "$ARTIFACT_DIR/graphql-empty.json" -w "%{http_code}" "$BASE/api/v1/server/graphql")
    [ "$GRAPHQL_EMPTY_STATUS" = 422 ] || fail "GraphQL GET without a query returned $GRAPHQL_EMPTY_STATUS, want 422"
    grep -Eiq '^Content-Type:[[:space:]]*application/graphql-response[+]json' "$ARTIFACT_DIR/graphql-empty.headers" || fail "GraphQL missing-query response has the wrong content type"
    jq -er ".errors[0].message" "$ARTIFACT_DIR/graphql-empty.json" | grep -Fx "Missing required query parameter: query" >/dev/null || fail "GraphQL missing-query error text does not match the contract"
    jq -e "has(\"data\") | not" "$ARTIFACT_DIR/graphql-empty.json" >/dev/null || fail "GraphQL missing-query response unexpectedly includes data"
    [ "$(status "$BASE/api/v1/server/mcp")" = 405 ] || fail "MCP GET must be rejected"
    curl -q -LSsf -H "Content-Type: application/json" \
      -d "{\"query\":\"{ cities(limit: 1) { cities { name } } }\"}" "$BASE/api/v1/server/graphql" \
      | jq -e .data.cities.cities[0].name >/dev/null || fail "GraphQL POST query"
    curl -q -LSsf -H "Accept: text/plain" "$BASE/api/v1/cities/search?q=London" | grep -i London >/dev/null || fail "API text negotiation"
    [ "$(status "$BASE/__citylist_missing_route__")" = 404 ] || fail "unknown page must return 404"
    INVALID_CITY_STATUS=$(status "$BASE/api/v1/cities/not-an-id")
    [ "$INVALID_CITY_STATUS" = 400 ] || [ "$INVALID_CITY_STATUS" = 404 ] || fail "invalid city identifier returned $INVALID_CITY_STATUS"
    [ "$(curl -q -LSs -o /dev/null -w "%{http_code}" -X POST "$BASE/server/preferences")" = 403 ] || fail "CSRF must reject a form POST without token"
    curl -q -LSsf -X POST -H "Content-Type: application/json" -d "{\"latitude\":51.5072,\"longitude\":-0.1276}" "$BASE/api/v1/cities/coordinates" >/dev/null || fail "coordinate POST"

    echo "=== Operator and owner token checks ==="
    SECRETS=/config/citylist/secrets.yml
    if [ ! -f "$SECRETS" ]; then fail "server secrets.yml missing"; else
      OPERATOR_TOKEN=$(awk "/^    token:/ {print; exit}" "$SECRETS" | sed "s/^    token:[[:space:]]*//")
    fi
    [ -n "${OPERATOR_TOKEN:-}" ] || fail "operator token missing from secrets.yml"
    [ "$(curl -q -LSs -o /dev/null -w "%{http_code}" "$BASE/api/v1/server/auth/check")" = 401 ] || fail "missing bearer token accepted"
    [ "$(curl -q -LSs -o /dev/null -w "%{http_code}" -H "Authorization: Bearer invalid-citylist-token" "$BASE/api/v1/server/auth/check")" = 401 ] || fail "invalid bearer token accepted"
    curl -q -LSsf -H "Authorization: Bearer $OPERATOR_TOKEN" "$BASE/api/v1/server/auth/check" | jq -r .data.kind | grep -x operator >/dev/null || fail "operator bearer token rejected"
    [ "$(curl -q -LSs -o /dev/null -w "%{http_code}" -X POST -H "Content-Type: application/json" -d "{}" "$BASE/api/v1/server/mcp")" = 401 ] || fail "MCP accepted missing bearer token"
    OWNER_TOKEN=$(curl -q -LSsf -X POST -H "Content-Type: application/json" -d "{}" "$BASE/api/v1/server/preferences/tokens/primary" | jq -r ".data.owner_token // empty")
    [ -n "$OWNER_TOKEN" ] || fail "primary owner token issuance"
    if [ -n "$OWNER_TOKEN" ]; then
      curl -q -LSsf -H "Authorization: Bearer $OWNER_TOKEN" "$BASE/api/v1/server/preferences/tokens" | jq -e .ok >/dev/null || fail "owner token management authorization"
      [ "$(curl -q -LSs -o /dev/null -w "%{http_code}" -X POST -H "Authorization: Bearer $OWNER_TOKEN" -H "Content-Type: application/json" -d "{}" "$BASE/api/v1/server/preferences/tokens/primary")" = 409 ] || fail "duplicate primary token issuance should conflict"
    fi

    echo "=== CLI end-to-end requests ==="
    /app/citylist-cli --server "$BASE" --token "$OPERATOR_TOKEN" search London GB >/dev/null || fail "CLI city search"
    /app/citylist-cli --server "$BASE" --token "$OPERATOR_TOKEN" city 2643743 >/dev/null || fail "CLI city lookup"
    /app/citylist-cli --server "$BASE" --token "$OPERATOR_TOKEN" zipcode 10001 >/dev/null || fail "CLI ZIP lookup"
    /app/citylist-cli --server "$BASE" --token "$OPERATOR_TOKEN" zip-search York NY >/dev/null || fail "CLI ZIP search"
    /app/citylist-cli --server "$BASE" --token "$OPERATOR_TOKEN" stats >/dev/null || fail "CLI stats"

    echo "=== Overlay contracts ==="
    HEALTH=$(curl -q -LSsf "$BASE/api/v1/server/healthz")
    OUTBOUND_NETWORK=false
    if curl -q -LSsf --max-time 8 https://check.torproject.org/ -o /dev/null; then OUTBOUND_NETWORK=true; fi
    TOR_ENABLED=$(echo "$HEALTH" | jq -r .features.tor.enabled)
    TOR_STATUS=$(echo "$HEALTH" | jq -r .features.tor.status)
    [ "$TOR_ENABLED" = true ] || fail "Tor should be enabled when the image includes tor"
    case "$TOR_STATUS" in starting|healthy|unavailable) ;; *) fail "invalid Tor status $TOR_STATUS" ;; esac
    if [ "$TOR_STATUS" = starting ]; then
      for _ in $(seq 1 "$TOR_WAIT"); do
        HEALTH=$(curl -q -LSsf "$BASE/api/v1/server/healthz")
        TOR_STATUS=$(echo "$HEALTH" | jq -r .features.tor.status)
        [ "$TOR_STATUS" = healthy ] && break
        sleep 1
      done
    fi
    if [ "$TOR_STATUS" = healthy ]; then
      [ "$(echo "$HEALTH" | jq -r .checks.tor)" = ok ] || fail "Tor check must be ok when healthy"
      echo "$HEALTH" | jq -r .features.tor.hostname | grep -Eq "^[a-z2-7]{56}\.onion$" || fail "Tor hostname format"
    elif [ "$OUTBOUND_NETWORK" = true ] || [ "$REQUIRE_OVERLAY" = 1 ]; then
      fail "Tor bootstrap required but not healthy"
    else
      echo "SKIP: no outbound network; Tor status is $TOR_STATUS" >&2
    fi
    [ "$(echo "$HEALTH" | jq -r .features.i2p.enabled)" = true ] || fail "container I2P default enabled"
    [ "$(echo "$HEALTH" | jq -r .features.i2p.provider)" = i2pd ] || fail "I2P provider"
    I2P_STATUS=$(echo "$HEALTH" | jq -r .features.i2p.status)
    case "$I2P_STATUS" in disabled|starting|healthy|unavailable) ;; *) fail "invalid I2P status $I2P_STATUS" ;; esac
    if [ "$I2P_STATUS" = starting ]; then
      for _ in $(seq 1 "$I2P_WAIT"); do
        HEALTH=$(curl -q -LSsf "$BASE/api/v1/server/healthz")
        I2P_STATUS=$(echo "$HEALTH" | jq -r .features.i2p.status)
        [ "$I2P_STATUS" = healthy ] && break
        sleep 1
      done
    fi
    if [ "$I2P_STATUS" = healthy ]; then
      [ "$(echo "$HEALTH" | jq -r .checks.i2p)" = ok ] || fail "I2P check must be ok when healthy"
      echo "$HEALTH" | jq -r .features.i2p.hostname | grep -Eq "^[a-z2-7]{52}\.b32\.i2p$" || fail "I2P hostname format"
    elif [ "$REQUIRE_OVERLAY" = 1 ]; then
      fail "I2P bootstrap required but not healthy"
    else
      echo "SKIP: I2P did not bootstrap (status $I2P_STATUS)" >&2
    fi
    if echo "$HEALTH" | grep -Eq "/(etc|var|home|config|data)/"; then fail "health response leaks a filesystem path"; fi
    if [ "$FAILURES" -gt 0 ]; then echo "$FAILURES Docker integration checks failed" >&2; exit 1; fi
    echo "Docker integration checks passed."
  '
