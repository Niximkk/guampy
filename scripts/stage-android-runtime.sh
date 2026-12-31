#!/usr/bin/env bash
set -euo pipefail

ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
: "${GUAMP_STAGE_DIR:?Set GUAMP_STAGE_DIR to a new local staging directory}"
PROJECT_VERSION=$(<"$ROOT/VERSION")
[[ "$PROJECT_VERSION" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] || {
  echo "VERSION must contain one valid v-prefixed semantic version" >&2
  exit 1
}
GUAMP_CONTAINERD_CONFIG=${GUAMP_CONTAINERD_CONFIG:-"$ROOT/networking/guamp-netd/deploy/lab/containerd.toml.example"}
GUAMP_NETD_CONFIG=${GUAMP_NETD_CONFIG:-"$ROOT/networking/guamp-netd/config.example.json"}

required=(
  GUAMP_DOCKER_CLI GUAMP_DOCKER_COMPOSE GUAMP_DOCKERD GUAMP_CONTAINERD GUAMP_CONTAINERD_SHIM
  GUAMP_RUNC GUAMP_NETD GUAMP_DROPBEAR GUAMP_DROPBEARKEY GUAMP_DROPBEAR_PASSWORD_TOOL GUAMP_SCP
)
for name in "${required[@]}"; do
  [[ -f ${!name:-} ]] || { echo "$name must name a regular input file" >&2; exit 1; }
done
if [[ -n ${GUAMP_BASH:-} ]]; then
  [[ -f $GUAMP_BASH ]] || { echo "GUAMP_BASH must name a regular input file" >&2; exit 1; }
  [[ -n ${GUAMP_SHELL_LAUNCHER:-} && -f $GUAMP_SHELL_LAUNCHER ]] || {
    echo "GUAMP_SHELL_LAUNCHER must name the built Android login-shell launcher when GUAMP_BASH is set" >&2
    exit 1
  }
fi
if [[ -n ${GUAMP_DOCKER_COMPLETION:-} ]]; then
  [[ -f $GUAMP_DOCKER_COMPLETION ]] || {
    echo "GUAMP_DOCKER_COMPLETION must name a verified completion file" >&2
    exit 1
  }
fi
if [[ -n ${GUAMP_BASH_COMPLETION_DIR:-} || -n ${GUAMP_DOCKER_COMPLETION:-} ]]; then
  [[ -n ${GUAMP_BASH_COMPLETION_DIR:-} && -n ${GUAMP_DOCKER_COMPLETION:-} ]] || {
    echo "GUAMP_BASH_COMPLETION_DIR and GUAMP_DOCKER_COMPLETION must be supplied together" >&2
    exit 1
  }
  [[ -f $GUAMP_BASH_COMPLETION_DIR/bash_completion &&
     -f $GUAMP_BASH_COMPLETION_DIR/000_bash_completion_compat.bash &&
     -f $GUAMP_BASH_COMPLETION_DIR/COPYING ]] || {
    echo "GUAMP_BASH_COMPLETION_DIR must contain the verified core, compatibility file, and COPYING" >&2
    exit 1
  }
  verify_sha256() {
    local expected=$1 file=$2 actual
    actual=$(sha256sum "$file") || return 1
    actual=${actual%% *}
    [[ $actual == "$expected" ]]
  }
  if ! verify_sha256 \
      f347b832c91d44358bb335e69fa7576241d67040795a1a4d8897317c739d35b1 \
      "$GUAMP_BASH_COMPLETION_DIR/bash_completion" ||
     ! verify_sha256 \
      ffe73ddfefc93936eae2a8aac8a3f749da8ed160485717393a272e84f9c754e2 \
      "$GUAMP_BASH_COMPLETION_DIR/000_bash_completion_compat.bash" ||
     ! verify_sha256 \
      8177f97513213526df2cf6184d8ff986c675afb514d4e68a404010521b880643 \
      "$GUAMP_BASH_COMPLETION_DIR/COPYING" ||
     ! verify_sha256 \
      9bd4e4d1e5692aeb3fbf7558cdc8c1dc23bc3e1116130471e2ecafbe0e20577b \
      "$GUAMP_DOCKER_COMPLETION"; then
    echo "SSH completion inputs do not match their pinned checksums" >&2
    exit 1
  fi
fi
[[ -f $GUAMP_CONTAINERD_CONFIG && -f $GUAMP_NETD_CONFIG ]] || {
  echo "both reviewed runtime configuration files must exist" >&2
  exit 1
}
[[ ! -e $GUAMP_STAGE_DIR ]] || {
  echo "staging directory already exists; choose a new path: $GUAMP_STAGE_DIR" >&2
  exit 1
}

mkdir -p "$GUAMP_STAGE_DIR"
stage=$GUAMP_STAGE_DIR
lab="$stage/data/adb/homeserver/lab"
ssh="$stage/data/adb/homeserver/ssh"
ssh_home_templates="$ssh/share/shell"
service="$stage/data/adb/service.d"
mkdir -p "$stage/data/adb/homeserver/bin" "$lab/bin" "$lab/config" "$lab/scripts" \
  "$ssh/bin" "$ssh_home_templates/bash_completion.d" "$ssh_home_templates/completions" \
  "$ssh/share/licenses" "$service"
install -m 0600 "$ROOT/VERSION" "$ssh/guampy-version"

install -m 0755 "$GUAMP_DOCKER_CLI" "$stage/data/adb/homeserver/bin/docker"
install -m 0755 "$GUAMP_DOCKER_COMPOSE" "$lab/bin/docker-compose"
install -m 0755 "$GUAMP_DOCKERD" "$lab/bin/dockerd"
install -m 0755 "$GUAMP_CONTAINERD" "$lab/bin/containerd"
install -m 0755 "$GUAMP_CONTAINERD_SHIM" "$lab/bin/containerd-shim-runc-v2"
install -m 0755 "$GUAMP_RUNC" "$lab/bin/runc-guamp"
install -m 0755 "$GUAMP_NETD" "$lab/bin/guamp-netd"
install -m 0755 "$GUAMP_DROPBEAR" "$ssh/bin/dropbear"
install -m 0755 "$GUAMP_DROPBEARKEY" "$ssh/bin/dropbearkey"
install -m 0755 "$GUAMP_DROPBEAR_PASSWORD_TOOL" "$ssh/bin/guamp-ssh-password"
install -m 0755 "$GUAMP_SCP" "$ssh/bin/scp"
if [[ -n ${GUAMP_BASH:-} ]]; then
  [[ -f $GUAMP_BASH ]] || { echo "GUAMP_BASH must name a regular input file" >&2; exit 1; }
  install -m 0755 "$GUAMP_BASH" "$ssh/bin/bash"
fi
if [[ -n ${GUAMP_SHELL_LAUNCHER:-} ]]; then
  [[ -f $GUAMP_SHELL_LAUNCHER ]] || {
    echo "GUAMP_SHELL_LAUNCHER must name a regular input file" >&2
    exit 1
  }
  install -m 0755 "$GUAMP_SHELL_LAUNCHER" "$ssh/bin/guampy-shell"
fi
install -m 0755 "$ROOT/networking/guamp-netd/deploy/ssh/guampy-motd" "$ssh/bin/guampy-motd"
install -m 0755 "$ROOT/networking/guamp-netd/deploy/ssh/guampy-hostname" "$ssh/bin/guampy-hostname"
install -m 0755 "$ROOT/networking/guamp-netd/deploy/ssh/docker" "$ssh/bin/docker"
install -m 0755 "$ROOT/networking/guamp-netd/deploy/ssh/docker-compose" "$ssh/bin/docker-compose"
install -m 0755 "$ROOT/networking/guamp-netd/deploy/ssh/configure-password.sh" \
  "$ssh/configure-password.sh"
install -m 0755 "$ROOT/networking/guamp-netd/deploy/ssh/configure-shell-environment.sh" \
  "$ssh/configure-shell-environment.sh"
install -m 0755 "$ROOT/networking/guamp-netd/deploy/ssh/configure-prompt-hostname.sh" \
  "$ssh/configure-prompt-hostname.sh"
install -m 0755 "$ROOT/networking/guamp-netd/deploy/ssh/configure-admin-username.sh" \
  "$ssh/configure-admin-username.sh"
install -m 0600 "$ROOT/networking/guamp-netd/deploy/ssh/shell/.profile" "$ssh_home_templates/.profile"
install -m 0600 "$ROOT/networking/guamp-netd/deploy/ssh/shell/.bash_profile" "$ssh_home_templates/.bash_profile"
install -m 0600 "$ROOT/networking/guamp-netd/deploy/ssh/shell/.bashrc" "$ssh_home_templates/.bashrc"
install -m 0600 "$ROOT/networking/guamp-netd/deploy/ssh/shell/.inputrc" "$ssh_home_templates/.inputrc"
if [[ -n ${GUAMP_BASH_COMPLETION_DIR:-} ]]; then
  install -m 0644 "$GUAMP_BASH_COMPLETION_DIR/bash_completion" \
    "$ssh_home_templates/bash_completion"
  install -m 0644 "$GUAMP_BASH_COMPLETION_DIR/000_bash_completion_compat.bash" \
    "$ssh_home_templates/bash_completion.d/000_bash_completion_compat.bash"
  install -m 0644 "$GUAMP_DOCKER_COMPLETION" "$ssh_home_templates/completions/docker"
  install -m 0644 "$GUAMP_BASH_COMPLETION_DIR/COPYING" \
    "$ssh/share/licenses/bash-completion-COPYING"
fi
install -m 0600 "$GUAMP_CONTAINERD_CONFIG" "$lab/config/containerd.toml"
install -m 0600 "$GUAMP_NETD_CONFIG" "$lab/config/netd.json"
install -m 0755 "$ROOT/deploy/scripts/start-runtime.sh" "$lab/scripts/start-runtime.sh"
install -m 0755 "$ROOT/deploy/scripts/setup-cgroups.sh" "$lab/scripts/setup-cgroups.sh"
install -m 0755 "$ROOT/networking/guamp-netd/deploy/lab/guamp-android-inet-groups.sh" \
  "$lab/scripts/guamp-android-inet-groups.sh"
install -m 0755 "$ROOT/networking/guamp-netd/deploy/magisk/service.d/guamp-lab.sh" \
  "$service/guamp-lab.sh"
install -m 0755 "$ROOT/networking/guamp-netd/deploy/magisk/service.d/guamp-ssh.sh" \
  "$service/guamp-ssh.sh"

(
  cd "$stage"
  find data -type f -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS
)
cat > "$stage/STAGING-NOTES.txt" <<'EOF'
Local GUAMP Android runtime staging tree.
This tree contains executable artifacts, reviewed runtime configuration, and
Magisk service scripts and optional native Bash shell defaults. It deliberately
excludes host keys, authorized keys, password verifiers, Tailscale
state/authentication, Docker state, and volumes.
Review paths, ownership, SELinux labels, config values, and hashes before any
separate device deployment. This script does not contact or modify a device.
EOF
chmod 0600 "$stage/SHA256SUMS" "$stage/STAGING-NOTES.txt"
echo "Staged locally at: $stage"
echo "No device transfer or installation was performed."
