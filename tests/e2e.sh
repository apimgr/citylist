#!/usr/bin/env bash
# @@License : WTFPL
set -euo pipefail

project_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
go_test_args=("$@")
remote_url=$(git -C "$project_root" remote get-url origin 2>/dev/null || true)
remote_path=${remote_url#*://}
if [[ "$remote_url" == *:* && "$remote_url" != *://* ]]; then remote_path=${remote_url#*:}; fi
remote_path=${remote_path%.git}
project_name=$(basename "${remote_path:-$project_root}")
project_org=$(basename "$(dirname "${remote_path:-$project_root}")")
temp_root=${TMPDIR:-/tmp}/$project_org
mkdir -p "$temp_root"
e2e_dir=$(mktemp -d "$temp_root/${project_name}-XXXXXXXX")
chmod 700 "$e2e_dir"
suffix=${e2e_dir##*-}
suffix=${suffix,,}
test_image="citylist:e2e-$suffix"
test_network="citylist-$suffix"
network_created=false
port=$((64000 + RANDOM % 1000))
volume_dir="$e2e_dir/volumes"
artifact_dir="$e2e_dir/artifacts"
hosts_file="$e2e_dir/hosts"
random_suffix() {
  printf '%08x' "$(((RANDOM << 15) | RANDOM))"
}
app_container_name="citylist-$suffix"
cache_container="citylist-$(random_suffix)"
mkdir -p "$volume_dir/config" "$volume_dir/data" "$artifact_dir"
mkdir -p "$volume_dir/config/citylist/server.d"
chmod 700 "$volume_dir"
# The service drops privileges after startup, so it must traverse the mounted roots.
chmod 711 "$volume_dir/config" "$volume_dir/data"
cat >"$volume_dir/config/citylist/server.d/security.yml" <<'EOF'
server:
  rate_limit:
    read: {requests: 10000, window: 60}
    write: {requests: 10000, window: 60}
    health: {requests: 10000, window: 60}
    strict: {requests: 10000, window: 60}
    auth_failures: {requests: 10000, window: 60}
    global_burst: 100000
EOF
compose() {
  CITYLIST_TEST_IMAGE="$test_image" CITYLIST_TEST_PORT="$port" CITYLIST_TEST_VOLUME_DIR="$volume_dir" \
    CITYLIST_TEST_APP_CONTAINER="$app_container_name" CITYLIST_TEST_CACHE_CONTAINER="$cache_container" \
    CITYLIST_TEST_NETWORK="$test_network" \
    docker compose --project-name "citylist-$suffix" --file "$project_root/docker/docker-compose.test.yml" "$@"
}
browser_container="citylist-$(random_suffix)"
cleanup() {
  status=$?
  if [[ "$status" -ne 0 ]]; then compose logs >"$artifact_dir/server.log" 2>&1 || true; fi
  compose down --volumes --remove-orphans >/dev/null 2>&1 || true
  if [[ "$network_created" == true ]]; then docker network rm "$test_network" >/dev/null 2>&1 || true; fi
  docker rm --force "$browser_container" >/dev/null 2>&1 || true
  docker image rm "$test_image" >/dev/null 2>&1 || true
  rm -rf -- "$volume_dir"
  if [[ "$status" -eq 0 ]]; then rm -rf -- "$e2e_dir"; else printf 'Failure artifacts retained at %s\n' "$artifact_dir" >&2; fi
  return "$status"
}
create_test_network() {
  local second_octet third_octet
  for second_octet in 254 253 252; do
    for third_octet in {0..255}; do
      if docker network create --internal --driver bridge \
        --subnet "10.${second_octet}.${third_octet}.0/24" "$test_network" >/dev/null 2>&1; then
        network_created=true
        return 0
      fi
    done
  done
  printf '%s\n' 'Unable to create an isolated Docker network with an available private subnet.' >&2
  return 1
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

if ! command -v docker >/dev/null 2>&1 || ! docker info >/dev/null 2>&1; then
  printf '%s\n' 'Browser E2E testing requires Docker.' >&2
  exit 1
fi

create_test_network
timeout -k 30 "${DOCKER_TIMEOUT:-3600}" docker build --tag "$test_image" --file "$project_root/docker/Dockerfile.dev" "$project_root"
compose up --detach --pull never
app_container_id=$(compose ps --all --quiet citylist)
ready=false
for _ in {1..60}; do
  health_status=""
  if [[ -n "$app_container_id" ]]; then
    health_status=$(docker inspect --format '{{.State.Health.Status}}' "$app_container_id" 2>/dev/null || true)
  fi
  if [[ "$health_status" == healthy ]]; then
    ready=true
    break
  fi
  sleep 2
done
if [[ "$ready" != true ]]; then
  printf 'Citylist did not become healthy in the allotted time; protected server logs will be retained at %s/server.log.\n' "$artifact_dir" >&2
  exit 1
fi
app_ip=$(docker inspect --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$app_container_id")
cat >"$hosts_file" <<EOF
127.0.0.1 localhost
::1 localhost ip6-localhost ip6-loopback
$app_ip citylist
$app_ip citylist.localhost
EOF
chmod 600 "$hosts_file"

# shellcheck disable=SC2016
timeout -k 30 "${DOCKER_TIMEOUT:-3600}" docker run --detach --name "$browser_container" --network "$test_network" --memory=2g --cpus=2 \
  --add-host="citylist:$app_ip" \
  --entrypoint /bin/sh chromedp/headless-shell:latest -c '
    socat TCP6-LISTEN:9222,fork,ipv6only=0 TCP4:127.0.0.1:9223 &
    exec /headless-shell/headless-shell --no-sandbox --use-gl=angle --use-angle=swiftshader \
      --remote-debugging-port=9223 --host-resolver-rules="$1"
  ' citylist "MAP citylist.localhost $app_ip"
browser_ip=$(docker inspect --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$browser_container")
browser_ready=false
for _ in {1..30}; do
  curl_container="citylist-$(random_suffix)"
  if timeout -k 10 60 docker run --rm --name "$curl_container" --network "$test_network" --memory=128m --cpus=0.5 \
    curlimages/curl:latest --fail --silent "http://$browser_ip:9222/json/version" >/dev/null 2>&1; then
    browser_ready=true
    break
  fi
  sleep 1
done
if [[ "$browser_ready" != true ]]; then
  docker logs "$browser_container" >&2 || true
  printf '%s\n' 'Headless Chromium did not become ready.' >&2
  exit 1
fi

test_container="citylist-$(random_suffix)"
if [[ -n "${E2E_TEST_REGEX:-}" ]]; then go_test_args+=(-run "$E2E_TEST_REGEX"); fi
bash "$HOME/.codex/hooks/test-lint-run.sh" test -- docker run --rm --name "$test_container" \
  --network "$test_network" --memory=4g --cpus=2 --user 0:0 \
  --mount "type=bind,source=$hosts_file,target=/etc/hosts,readonly" \
  -v "$project_root:/app" -v "$artifact_dir:/artifacts" \
  -v "$HOME/go/pkg/mod:/usr/local/share/go/pkg/mod" \
  -v "$HOME/.cache/go-build/citylist:/usr/local/share/go/cache" \
  -w /app -e CGO_ENABLED=0 -e GOFLAGS=-buildvcs=false \
  -e CITYLIST_BASE_URL="http://citylist.localhost" \
  -e E2E_OPERATOR_TOKEN="$(docker exec "$app_container_id" sh -ec 'sed -n "/^[[:space:]]*token:/ { s/^[[:space:]]*token:[[:space:]]*\\([^# ]*\\).*/\\1/p; q; }" /config/citylist/secrets.yml')" \
  -e CHROME_REMOTE_DEBUGGING_URL="ws://$browser_ip:9222" -e E2E_ARTIFACT_DIR=/artifacts \
  casjaysdev/go:latest go test -tags=e2e -v -timeout 30m "${go_test_args[@]}" ./tests/e2e/...
printf '%s\n' 'Browser E2E checks passed.'
