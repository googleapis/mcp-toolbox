# Copyright 2026 Google LLC
# 
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
# 
#      http://www.apache.org/licenses/LICENSE-2.0
# 
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

set -e

# --- Configuration (from Environment Variables) ---
# TARGET_ROOT: The directory to search for tests (e.g., docs/en/getting-started/quickstart/js)
# TARGET_LANG: python, js, go
# TABLE_NAME: Database table name to use
# SQL_FILE: Path to the SQL setup file
# AGENT_FILE_PATTERN: Filename to look for (e.g., quickstart.js or agent.py)

VERSION=$(cat ./cmd/version.txt)

# Process IDs & Logs
PROXY_PID=""
TOOLBOX_PID=""
TOOLBOX_YAML=""
PROXY_LOG="cloud_sql_proxy.log"
TOOLBOX_LOG="toolbox_server.log"

install_system_packages() {
  echo "Installing system packages..."
  apt-get update && apt-get install -y \
    postgresql-client \
    wget \
    gettext-base  \
    netcat-openbsd
    
  if [[ "$TARGET_LANG" == "python" ]]; then
    apt-get install -y python3-venv
  fi
}

start_cloud_sql_proxy() {
  echo "Starting Cloud SQL Proxy..."
  wget -q "https://storage.googleapis.com/cloud-sql-connectors/cloud-sql-proxy/v2.10.0/cloud-sql-proxy.linux.amd64" -O /usr/local/bin/cloud-sql-proxy
  chmod +x /usr/local/bin/cloud-sql-proxy
  rm -f -- "$PROXY_LOG" && (umask 077 && : > "$PROXY_LOG")
  cloud-sql-proxy "${CLOUD_SQL_INSTANCE}" > "$PROXY_LOG" 2>&1 &
  PROXY_PID=$!

  # Health Check
  for i in {1..30}; do
    if nc -z 127.0.0.1 5432; then
      echo "Cloud SQL Proxy is up and running."
      return
    fi
    sleep 1
  done
  echo "ERROR: Cloud SQL Proxy failed to start. Logs:"
  cat "$PROXY_LOG"
  exit 1
}

setup_toolbox() {
  echo "Setting up Toolbox server..."
  TOOLBOX_YAML=$(mktemp)
  printf '%s\n' "${TOOLS_YAML_CONTENT}" > "$TOOLBOX_YAML"
  unset TOOLS_YAML_CONTENT
  wget -q "https://storage.googleapis.com/mcp-toolbox-for-databases/v${VERSION}/linux/amd64/toolbox" -O "/toolbox"
  chmod +x "/toolbox"
  rm -f -- "$TOOLBOX_LOG" && (umask 077 && : > "$TOOLBOX_LOG")
  /toolbox --tools-file "$TOOLBOX_YAML" --disable-reload > "$TOOLBOX_LOG" 2>&1 &
  TOOLBOX_PID=$!
  
  # Health Check
  for i in {1..15}; do
    if nc -z 127.0.0.1 5000; then
      rm -f "$TOOLBOX_YAML"
      echo "Toolbox server is up and running."
      return
    fi
    sleep 1
  done
  rm -f "$TOOLBOX_YAML"
  echo "ERROR: Toolbox server failed to start. Logs:"
  cat "$TOOLBOX_LOG"
  exit 1
}

setup_db_table() {
  echo "Setting up database table $TABLE_NAME using $SQL_FILE..."
  export TABLE_NAME
  envsubst < "$SQL_FILE" | psql -h 127.0.0.1 -p 5432 -U "$DB_USER" -d "$DATABASE_NAME"
}

# Execute a command with an explicit, fail-closed environment allowlist so
# database credentials, Toolbox config, and any future Cloud Build secretEnv
# variables are never inherited by package installers or sample tests.
# Usage: run_clean_env <install|test> [KEY=VAL ...] -- <command> [args...]
run_clean_env() {
  local mode=$1
  shift

  local -a env_args=(
    "PATH=${PATH}"
    "HOME=${HOME}"
    "TMPDIR=${TMPDIR:-/tmp}"
    "LANG=${LANG:-C.UTF-8}"
  )

  # Non-secret toolchain and TLS variables forwarded only when already set.
  local var
  for var in USER GOPATH GOROOT GOCACHE GOMODCACHE GOPROXY GOTOOLCHAIN CGO_ENABLED \
    SSL_CERT_FILE SSL_CERT_DIR REQUESTS_CA_BUNDLE NODE_EXTRA_CA_CERTS; do
    if [ -n "${!var:-}" ]; then
      env_args+=("${var}=${!var}")
    fi
  done

  if [ "$mode" = "test" ]; then
    # Runtime-only LLM and GCP variables (never exposed to package installers).
    for var in GOOGLE_API_KEY GEMINI_API_KEY OPENAI_API_KEY GCP_PROJECT \
      GOOGLE_CLOUD_PROJECT GOOGLE_APPLICATION_CREDENTIALS GCE_METADATA_HOST; do
      if [ -n "${!var:-}" ]; then
        env_args+=("${var}=${!var}")
      fi
    done
  elif [ "$mode" != "install" ]; then
    echo "ERROR: Unknown run_clean_env mode: $mode" >&2
    return 1
  fi

  if [ -n "${CLEAN_ENV_USER:-}" ]; then
    env_args+=("USER=${CLEAN_ENV_USER}")
  fi

  while [ "$#" -gt 0 ] && [ "$1" != "--" ]; do
    env_args+=("$1")
    shift
  done
  if [ "$#" -eq 0 ] || [ "$1" != "--" ]; then
    echo "ERROR: run_clean_env requires '--' before command" >&2
    return 1
  fi
  shift

  if [ -n "${CLEAN_ENV_USER:-}" ]; then
    runuser -u "$CLEAN_ENV_USER" -- env -i "${env_args[@]}" "$@"
  else
    env -i "${env_args[@]}" "$@"
  fi
}

run_python_test() {
  local dir=$1
  local name=$(basename "$dir")
  echo "--- Running Python Test: $name ---"
  (
    cd "$dir" || exit 1
    local venv_dir="${PWD}/.venv"
    rm -rf "$venv_dir"
    run_clean_env install -- python3 -m venv "$venv_dir" || exit 1
    run_clean_env install \
      "VIRTUAL_ENV=${venv_dir}" \
      "PATH=${venv_dir}/bin:${PATH}" \
      -- "${venv_dir}/bin/pip" install -q -r requirements.txt pytest || exit 1
    
    cd .. || exit 1
    local test_file=$(find . -maxdepth 1 -name "*test.py" | head -n 1)
    local rc=0
    if [ -n "$test_file" ]; then
        echo "Found native test: $test_file. Running pytest..."
        run_clean_env test \
          "VIRTUAL_ENV=${venv_dir}" \
          "PATH=${venv_dir}/bin:${PATH}" \
          "ORCH_NAME=${name}" \
          "PYTHONPATH=../" \
          -- "${venv_dir}/bin/pytest" "$test_file" || rc=$?
    else
        echo "No native test found. running agent directly..."
        run_clean_env test \
          "VIRTUAL_ENV=${venv_dir}" \
          "PATH=${venv_dir}/bin:${PATH}" \
          "PYTHONPATH=../" \
          -- "${venv_dir}/bin/python3" "${name}/${AGENT_FILE_PATTERN}" || rc=$?
    fi
    rm -rf "$venv_dir"
    exit "$rc"
  )
}

run_js_test() {
  local dir=$1
  local name=$(basename "$dir")
  local parent_dir=$(dirname "$dir")
  echo "--- Running JS Test: $name ---"
  (
    local work_dir
    work_dir=$(mktemp -d) || exit 1
    trap 'rm -rf -- "$work_dir"' EXIT

    mkdir -p "$work_dir/.home/.npm" || exit 1
    while IFS= read -r -d '' f; do
      cp -P -- "$f" "$work_dir/" || exit 1
    done < <(find "$parent_dir" -maxdepth 1 -type f -print0)
    cp -rPT -- "$dir" "$work_dir/$name" || exit 1
    rm -rf -- "$work_dir/$name/node_modules"

    local CLEAN_ENV_USER=""
    if [ "$(id -u)" -eq 0 ]; then
      if ! command -v runuser >/dev/null 2>&1 || ! id -u node >/dev/null 2>&1; then
        echo "ERROR: Cannot drop privileges for JS sample tests: runuser or node user unavailable." >&2
        exit 1
      fi
      chown -hR -- node:node "$work_dir" || exit 1
      chmod 700 -- "$work_dir" || exit 1
      chmod -R u+rwX -- "$work_dir" || exit 1
      CLEAN_ENV_USER="node"
    fi

    cd "$work_dir/$name" || exit 1
    if [ -f "package-lock.json" ]; then
      run_clean_env install \
        "HOME=${work_dir}/.home" \
        "npm_config_cache=${work_dir}/.home/.npm" \
        "npm_config_ignore_scripts=true" \
        -- npm ci -q --ignore-scripts || exit 1
    else
      run_clean_env install \
        "HOME=${work_dir}/.home" \
        "npm_config_cache=${work_dir}/.home/.npm" \
        "npm_config_ignore_scripts=true" \
        -- npm install -q --ignore-scripts || exit 1
    fi
    
    cd "$work_dir" || exit 1
    # Looking for a JS test file in the parent directory
    local test_file=$(find . -maxdepth 1 -name "*test.js" | head -n 1)
    local rc=0
    if [ -n "$test_file" ]; then
        echo "Found native test: $test_file. Running node --test..."
        run_clean_env test \
          "HOME=${work_dir}/.home" \
          "npm_config_cache=${work_dir}/.home/.npm" \
          "npm_config_ignore_scripts=true" \
          "ORCH_NAME=${name}" \
          -- node --test "$test_file" || rc=$?
    else
        echo "No native test found. running agent directly..."
        run_clean_env test \
          "HOME=${work_dir}/.home" \
          "npm_config_cache=${work_dir}/.home/.npm" \
          "npm_config_ignore_scripts=true" \
          -- node "${name}/${AGENT_FILE_PATTERN}" || rc=$?
    fi
    exit "$rc"
  )
}

run_go_test() {
  local dir=$1
  local name=$(basename "$dir")

  # TODO: Re-enable 'langchain' Go test once tmc/langchaingo supports thought_signature on Gemini 3+ (#1464)
  if [ "$name" == "openAI" ] || [ "$name" == "langchain" ]; then
      echo -e "\nSkipping framework '${name}': Temporarily excluded."
      return 0
  fi

  echo "--- Running Go Test: $name ---"
  (
    cd "$dir" || exit 1
    if [ -f "go.mod" ]; then
      run_clean_env install -- go mod tidy || exit 1
    fi
    
    cd .. || exit 1
    local test_file=$(find . -maxdepth 1 -name "*test.go" | head -n 1)
    local rc=0
    if [ -n "$test_file" ]; then
        echo "Found native test: $test_file. Running go test..."
        run_clean_env test \
          "ORCH_NAME=${name}" \
          "SAMPLE_TEST_MAX_ATTEMPTS=1" \
          -- go test -v ./... || rc=$?
    else
        echo "No native test found. running agent directly..."
        cd "$name" || exit 1
        run_clean_env test -- go run "." || rc=$?
    fi
    exit "$rc"
  )
}

is_transient_llm_error() {
  local log_file=$1
  grep -qiE '(Error 503|503 Service Unavailable|Status: UNAVAILABLE|"status":[[:space:]]*"UNAVAILABLE"|experiencing high demand|Error 429|429 Too Many Requests|RESOURCE_EXHAUSTED|overloaded)' "$log_file"
}

run_with_retry() {
  local max_attempts=3
  local delay=10
  local attempt=1
  local log_file
  log_file=$(mktemp)

  while [ "$attempt" -le "$max_attempts" ]; do
    local rc=0
    set +e
    "$@" 2>&1 | tee "$log_file"
    rc=${PIPESTATUS[0]}
    set -e

    if [ "$rc" -eq 0 ]; then
      rm -f "$log_file"
      return 0
    fi

    if [ "$attempt" -lt "$max_attempts" ] && is_transient_llm_error "$log_file"; then
      echo "WARN: Transient upstream LLM error detected (attempt ${attempt}/${max_attempts}). Resetting DB table and retrying in ${delay}s..."
      setup_db_table
      sleep "$delay"
      delay=$((delay * 2))
      attempt=$((attempt + 1))
      : > "$log_file"
      continue
    fi

    rm -f "$log_file"
    return "$rc"
  done
}

cleanup() {
  echo "Cleaning up background processes..."
  [ -n "$TOOLBOX_PID" ] && kill "$TOOLBOX_PID" || true
  [ -n "$PROXY_PID" ] && kill "$PROXY_PID" || true
  [ -n "$TOOLBOX_YAML" ] && rm -f "$TOOLBOX_YAML" || true
}
trap cleanup EXIT

# --- Execution ---
install_system_packages
start_cloud_sql_proxy

export PGHOST=127.0.0.1
export PGPORT=5432
export PGPASSWORD="$DB_PASSWORD"
export GOOGLE_API_KEY="$GOOGLE_API_KEY"

setup_toolbox
setup_db_table

echo "Scanning $TARGET_ROOT for tests with pattern $AGENT_FILE_PATTERN..."

while read -r agent_file; do
    sample_dir=$(dirname "$agent_file")
    if [[ "$TARGET_LANG" == "python" ]]; then
        run_with_retry run_python_test "$sample_dir"
    elif [[ "$TARGET_LANG" == "js" ]]; then
        run_with_retry run_js_test "$sample_dir"
    elif [[ "$TARGET_LANG" == "go" ]]; then
        run_with_retry run_go_test "$sample_dir"
    fi
done < <(find "$TARGET_ROOT" -name "$AGENT_FILE_PATTERN" | sort)
