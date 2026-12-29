#!/usr/bin/env bash
set -Eeuo pipefail

release_dir=$1
revision=$2
[[ "$revision" =~ ^[a-f0-9]{40}$ ]]
service=grovix-compiler.service
binary=/usr/local/bin/grovix-executor
config_dir=/etc/systemd/system/$service.d
runner_env=$config_dir/90-deploy.env
override=$config_dir/90-deploy.conf
queue_env=/etc/grovix-queue.env
runner_image="go-executor:$revision"
queue_image="grovix-queue:$revision"

# Serialize changes even if an older GitHub job is cancelled mid-deploy.
exec 9>/run/lock/grovix-executor-deploy.lock
flock -w 120 9
systemctl cat "$service" >/dev/null
test -x "$binary"
install -d -m 0755 "$config_dir"
backup=$(mktemp -d)
trap 'rm -rf -- "$backup"' EXIT
cp -p "$binary" "$backup/executor"
for file in "$runner_env" "$override"; do
  if [[ -e "$file" ]]; then cp -p "$file" "$backup/$(basename "$file")"; fi
done

prev_queue_image=$(docker inspect --format '{{.Config.Image}}' grovix-queue 2>/dev/null || true)

# Ensure /etc/grovix-queue.env has EXECUTION_SERVICE_API_KEY without hardcoding secrets.
if [[ ! -s "$queue_env" ]]; then
  api_key=$(systemctl show "$service" -p Environment --value | tr ' ' '\n' | sed -n 's/^EXECUTION_SERVICE_API_KEY=//p' | head -n1 || true)
  if [[ -z "$api_key" ]]; then
    for envfile in $(systemctl show "$service" -p EnvironmentFiles --value | awk '{print $1}' | sed 's/^-//'); do
      if [[ -r "$envfile" ]]; then
        api_key=$(sed -n 's/^EXECUTION_SERVICE_API_KEY=//p' "$envfile" | head -n1 || true)
        if [[ -n "$api_key" ]]; then break; fi
      fi
    done
  fi
  if [[ -n "$api_key" ]]; then
    umask 077
    printf 'EXECUTION_SERVICE_API_KEY=%s\n' "$api_key" > "$queue_env"
    chmod 0600 "$queue_env"
  fi
fi

docker load --input "$release_dir/runner.tar"
docker tag go-executor:test "$runner_image"

has_queue_tar=0
if [[ -f "$release_dir/queue.tar" ]]; then
  docker load --input "$release_dir/queue.tar"
  docker tag grovix-queue:test "$queue_image"
  has_queue_tar=1
fi

if [[ -f "$release_dir/redis.tar" ]]; then
  docker load --input "$release_dir/redis.tar"
fi

rollback() {
  local status=$?
  trap - ERR
  set +e
  docker rm -f grovix-queue >/dev/null 2>&1 || true
  if [[ -n "$prev_queue_image" && -s "$queue_env" ]]; then
    docker run -d --name grovix-queue --restart unless-stopped --network host \
      --env-file "$queue_env" \
      -e REDIS_URL=redis://127.0.0.1:6379 \
      -e GO_ENGINE_URL=http://127.0.0.1:3001 \
      -e LISTEN_HOST=127.0.0.1 \
      -e PORT=3000 \
      "$prev_queue_image" >/dev/null 2>&1 || true
  fi
  install -m 0755 "$backup/executor" "$binary.rollback"
  mv -fT "$binary.rollback" "$binary"
  for file in "$runner_env" "$override"; do
    if [[ -e "$backup/$(basename "$file")" ]]; then
      install -m 0644 "$backup/$(basename "$file")" "$file"
    else
      rm -f -- "$file"
    fi
  done
  systemctl daemon-reload
  systemctl restart "$service"
  exit "$status"
}

trap rollback ERR

if [[ "$has_queue_tar" -eq 1 && -s "$queue_env" ]]; then
  printf 'SANDBOX_IMAGE=%s\nLISTEN_ADDR=127.0.0.1:3001\n' "$runner_image" > "$backup/new.env"
else
  printf 'SANDBOX_IMAGE=%s\n' "$runner_image" > "$backup/new.env"
fi
printf '[Service]\nEnvironmentFile=%s\n' "$runner_env" > "$backup/new.conf"
install -m 0644 "$backup/new.env" "$runner_env"
install -m 0644 "$backup/new.conf" "$override"
install -m 0755 "$release_dir/executor" "$binary.next"
mv -fT "$binary.next" "$binary"
systemctl daemon-reload
systemctl restart "$service"

wait_for_url() {
  local url=$1
  local label=$2
  for ((attempt = 1; attempt <= 25; attempt++)); do
    if curl -fsS --max-time 2 "$url" >/dev/null; then
      return 0
    fi
    sleep 1
  done
  echo "$label did not become healthy" >&2
  return 1
}

if [[ "$has_queue_tar" -eq 1 && -s "$queue_env" ]]; then
  wait_for_url "http://127.0.0.1:3001/health" "Execution engine"

  if ! docker ps --format '{{.Names}}' | grep -qx 'grovix-redis'; then
    docker rm -f grovix-redis >/dev/null 2>&1 || true
    docker run -d --name grovix-redis --restart unless-stopped \
      -p 127.0.0.1:6379:6379 \
      redis:7-alpine \
      redis-server --save "" --appendonly no --maxmemory 512mb --maxmemory-policy noeviction >/dev/null
  fi

  docker rm -f grovix-queue >/dev/null 2>&1 || true
  docker run -d --name grovix-queue --restart unless-stopped --network host \
    --env-file "$queue_env" \
    -e REDIS_URL=redis://127.0.0.1:6379 \
    -e GO_ENGINE_URL=http://127.0.0.1:3001 \
    -e LISTEN_HOST=127.0.0.1 \
    -e PORT=3000 \
    "$queue_image" >/dev/null

  wait_for_url "http://127.0.0.1:3000/health" "Queue gateway"
else
  wait_for_url "http://127.0.0.1:3000/health" "Execution engine"
fi

trap - ERR
echo "Deployed $revision"
