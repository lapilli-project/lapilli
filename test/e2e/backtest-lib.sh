# shellcheck shell=bash
# The Gitea and Prometheus the pull request backtests' end-to-end tests run
# against (backtest.sh, backtest-jenkins.sh): the pinned images, the check
# helpers, both servers in Docker, the accounts and the repository, and the
# rules a pull request changes. The caller sets p, the containers' prefix,
# and work, its directory, and may set GITEA_PUBLISH (docker's -p for
# Gitea's port, 127.0.0.1::3000 unless given) and GITEA_ARGS, an array of
# more docker run arguments of Gitea's.
# shellcheck disable=SC2034,SC2154 # what the scripts that source it set and read

prom=${PROMETHEUS_IMAGE:-prom/prometheus:v3.5.0@sha256:63805ebb8d2b3920190daf1cb14a60871b16fd38bed42b857a3182bc621f4996}
gitea=gitea/gitea:28.3.0-rootless@sha256:40c5a68a0463c0940e1ae32626c8300dd0572f3558e390073ad8379ca67c0e1d
# Which images this run was given (an override is pulled, and its digest said).
if [ -n "${PROMETHEUS_IMAGE:-}" ]; then
  docker pull -q "$PROMETHEUS_IMAGE" >/dev/null 2>&1 || true
  echo "PROMETHEUS_IMAGE=$PROMETHEUS_IMAGE ($(docker image inspect --format '{{index .RepoDigests 0}}' "$PROMETHEUS_IMAGE" 2>/dev/null || true))"
fi

fail=0
check() { # what, got, want (an extended regexp)
  if grep -qE -- "$3" <<<"$2"; then
    echo "ok: $1"
    return
  fi
  # Of a job's log, what a check reads are the recipe's lines and the
  # job's "merged:": those alone, where there are any.
  local got
  got=$(grep -E '^(gitea|github|gitlab)\.sh: |^merged: ' <<<"$2" || true)
  printf 'FAILED: %s: want %s, got:\n%s\n' "$1" "$3" "${got:-$2}"
  fail=1
}
until_true() { # seconds, command...: run it until it succeeds
  local end=$(($(date +%s) + $1))
  shift
  until "$@" >/dev/null 2>&1; do
    [ "$(date +%s)" -lt "$end" ] || return 1
    sleep 2
  done
}

# servers: both servers up, their URLs in gt and pu, started the time they
# were.
servers() {
  mkdir -p "$work/secrets" "$work/prom"
  # A fetch that needs credentials fails, rather than asks for them.
  export GIT_CONFIG_GLOBAL=$work/gitconfig GIT_CONFIG_NOSYSTEM=1 GIT_TERMINAL_PROMPT=0
  printf '[user]\n\tname = Reviewer\n\temail = rev@example.com\n[init]\n\tdefaultBranch = main\n[commit]\n\tgpgsign = false\n' >"$GIT_CONFIG_GLOBAL"

  docker network create "$p" >/dev/null
  docker run -d --name "$p-gitea" --network "$p" -p "${GITEA_PUBLISH:-127.0.0.1::3000}" \
    -e GITEA__security__INSTALL_LOCK=true -e GITEA__database__DB_TYPE=sqlite3 \
    -e GITEA__service__DISABLE_REGISTRATION=true ${GITEA_ARGS[@]+"${GITEA_ARGS[@]}"} "$gitea" >/dev/null
  # Prometheus scrapes itself every 2s: a minute of history is enough.
  printf 'global: {scrape_interval: 2s}\nscrape_configs:\n  - job_name: prometheus\n    static_configs: [{targets: ["localhost:9090"]}]\n' >"$work/prom/prometheus.yml"
  docker run -d --name "$p-prom" --network "$p" -p 127.0.0.1::9090 \
    -v "$work/prom/prometheus.yml:/etc/prometheus/prometheus.yml:ro" "$prom" --config.file=/etc/prometheus/prometheus.yml >/dev/null
  gt=http://$(docker port "$p-gitea" 3000/tcp | head -1)
  pu=http://$(docker port "$p-prom" 9090/tcp | head -1)
  until_true 120 curl -sf "$gt/api/v1/version"
  until_true 60 curl -sf "$pu/-/ready"
  started=$(date +%s)
}

# accounts: a reviewer's repository; a bot comments on its pull requests,
# and its token (write:issue, read:user) is the recipe's.
accounts() {
  for u in reviewer lapilli-bot victim; do
    docker exec "$p-gitea" gitea admin user create --username "$u" --password "e2e-$u-pass-123" \
      --email "$u@example.com" --must-change-password=false >/dev/null
  done
  docker exec "$p-gitea" gitea admin user generate-access-token --username reviewer --token-name r \
    --scopes write:repository,write:issue,write:user --raw | tail -1 >"$work/secrets/rev"
  docker exec "$p-gitea" gitea admin user generate-access-token --username lapilli-bot --token-name b \
    --scopes write:issue,read:repository,read:user --raw | tail -1 >"$work/secrets/bot"
  docker exec "$p-gitea" gitea admin user generate-access-token --username victim --token-name v \
    --scopes read:notification,read:user --raw | tail -1 >"$work/secrets/victim"
  rev=$(cat "$work/secrets/rev")
  gapi -X POST "$gt/api/v1/user/repos" -d '{"name":"monitoring","default_branch":"main","private":true}' >/dev/null
  gapi -X PUT "$gt/api/v1/repos/reviewer/monitoring/collaborators/lapilli-bot" -d '{"permission":"read"}' >/dev/null
  gapi -X PUT "$gt/api/v1/repos/reviewer/monitoring/collaborators/victim" -d '{"permission":"read"}' >/dev/null
  gapi -X POST "$gt/api/v1/repos/reviewer/monitoring/issues" -d '{"title":"An issue a path could reference"}' >/dev/null
}
gapi() { curl -sf -H "Authorization: token $rev" -H 'Content-Type: application/json' "$@"; }

rules() { # for, and more rules
  cat <<EOF
groups:
  - name: shop
    rules:
      # Fires all the time here: a scrape always takes some time.
      - alert: ScrapeSlow
        expr: scrape_duration_seconds{job="prometheus"} > 0.000001
        for: $1
        labels:
          severity: page
      - alert: TargetDown
        expr: up == 0
        for: 5m
        labels:
          severity: page
$2
EOF
}
comments() { gapi "$gt/api/v1/repos/reviewer/monitoring/issues/$1/comments"; }
