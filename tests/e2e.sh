#!/usr/bin/env bash
# @@License : WTFPL
set -euo pipefail

project_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
go_test_args=("$@")
project_name=$(sed -n 's/^project_name:[[:space:]]*//p' "$project_root/IDEA.md" | head -n1 | tr -d '[:space:]')
project_org=$(sed -n 's/^project_org:[[:space:]]*//p' "$project_root/IDEA.md" | head -n1 | tr -d '[:space:]')
internal_name=$(sed -n 's/^internal_name:[[:space:]]*//p' "$project_root/IDEA.md" | head -n1 | tr -d '[:space:]')
if [[ -z "$project_name" || -z "$project_org" || -z "$internal_name" ]]; then
  printf '%s\n' 'IDEA.md must define project_name, project_org, and internal_name.' >&2
  exit 1
fi
project_tmp_dir=${TMPDIR:-$HOME/.local/tmp}/$project_org/$internal_name
run_root="$project_tmp_dir/runs"
mkdir -p "$run_root" "$project_tmp_dir/go/mod" "$project_tmp_dir/go/build"
e2e_dir=$(mktemp -d "$run_root/$internal_name-XXXXXXXX")
chmod 700 "$e2e_dir"
random_suffix() {
  printf '%08x' "$(((RANDOM << 15) | RANDOM))"
}
suffix=$(random_suffix)
test_image="${project_name}:e2e-$suffix"
test_runner_image="${project_name}:e2e-runner-$suffix"
test_network="${project_name}-$suffix"
port=$((64000 + RANDOM % 1000))
volume_dir="$e2e_dir/volumes"
artifact_dir="$e2e_dir/artifacts"
hosts_file="$e2e_dir/hosts"
compose_file="$e2e_dir/docker-compose.yml"
test_tmp_dir="$e2e_dir/test-tmp"
mkdir -p "$volume_dir/config" "$volume_dir/data" "$artifact_dir"
mkdir -p "$test_tmp_dir"
cp "$project_root/docker/docker-compose.test.yml" "$compose_file"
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
  CITYLIST_TEST_IMAGE="$test_image" CITYLIST_TEST_PULL_POLICY=never \
    TEST_HOST_PORT="$port" TEST_RUN_NAME="${project_name}-$suffix" \
    docker compose --project-name "${project_name}-$suffix" --file "$compose_file" "$@"
}
browser_container="${project_name}-browser-$(random_suffix)"
cleanup() {
  status=$?
  if [[ "$status" -ne 0 ]]; then compose logs >"$artifact_dir/server.log" 2>&1 || true; fi
  compose down --volumes --remove-orphans >/dev/null 2>&1 || true
  docker rm --force "$browser_container" >/dev/null 2>&1 || true
  docker image rm "$test_image" >/dev/null 2>&1 || true
  docker image rm "$test_runner_image" >/dev/null 2>&1 || true
  rm -rf -- "$volume_dir"
  if [[ "$status" -eq 0 ]]; then rm -rf -- "$e2e_dir"; else printf 'Failure artifacts retained at %s\n' "$artifact_dir" >&2; fi
  return "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

if ! command -v docker >/dev/null 2>&1 || ! docker info >/dev/null 2>&1; then
  printf '%s\n' 'Browser E2E testing requires Docker.' >&2
  exit 1
fi

timeout -k 30 "${DOCKER_TIMEOUT:-3600}" docker build --tag "$test_image" --file "$project_root/docker/Dockerfile.dev" "$project_root"
timeout -k 30 "${DOCKER_TIMEOUT:-3600}" docker build --tag "$test_runner_image" --file - "$project_root" <<'EOF'
FROM casjaysdev/go:latest
WORKDIR /app
COPY . /app
EOF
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
  --network "$test_network" --memory=8g --cpus=2 --user 0:0 \
  --mount "type=bind,source=$hosts_file,target=/etc/hosts,readonly" \
  -v "$artifact_dir:/artifacts" -v "$project_tmp_dir:$project_tmp_dir" \
  -w /app -e PROJECT_TMP_DIR="$project_tmp_dir" -e TMPDIR="$test_tmp_dir" \
  -e GOMODCACHE=/usr/local/share/go/pkg/mod -e GOCACHE=/usr/local/share/go/cache \
  -v "$project_tmp_dir/go/mod:/usr/local/share/go/pkg/mod" \
  -v "$project_tmp_dir/go/build:/usr/local/share/go/cache" \
  -e CGO_ENABLED=0 -e GOFLAGS=-buildvcs=false \
  -e CITYLIST_BASE_URL="http://citylist.localhost" \
  -e E2E_OPERATOR_TOKEN="$(docker exec "$app_container_id" sh -ec 'awk "/^    token:/ {print; exit}" /config/citylist/secrets.yml | sed "s/^    token:[[:space:]]*//"')" \
  -e CHROME_REMOTE_DEBUGGING_URL="ws://$browser_ip:9222" -e E2E_ARTIFACT_DIR=/artifacts \
  "$test_runner_image" go test -tags=e2e -v -timeout 30m "${go_test_args[@]}" ./tests/e2e/...
printf '%s\n' 'Browser E2E checks passed.'
