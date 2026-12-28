#!/system/bin/sh
# Runs only in the private mount and network namespaces created by BusyBox.
set -eu

BASE=/data/adb/homeserver
LAB="$BASE/lab"
BB=/data/adb/magisk/busybox
RUN="$LAB/run"
LOGS="$LAB/logs"

export PATH="$LAB/bin:$BASE/bin:/system/bin:/system/xbin"
export HOME="$LAB"
export TMPDIR="$LAB/tmp"
export XDG_RUNTIME_DIR="$RUN"
export SSL_CERT_DIR=/system/etc/security/cacerts
umask 077

mkdir -p "$RUN" "$RUN/ctd" "$RUN/engine" "$LAB/tmp" "$LOGS"
CTD_OWNER=0
containerd_pid=

cleanup_runtime() {
    status=$?
    trap - EXIT
    if [ "$CTD_OWNER" = 1 ] && [ -n "$containerd_pid" ] && kill -0 "$containerd_pid" 2>/dev/null; then
        cmd=$(tr '\000' ' ' < "/proc/$containerd_pid/cmdline" 2>/dev/null || true)
        case "$cmd" in
            *"$LAB/config/containerd.toml"*)
                kill -TERM "$containerd_pid" 2>/dev/null || true
                n=0
                while kill -0 "$containerd_pid" 2>/dev/null && [ "$n" -lt 10 ]; do sleep 1; n=$((n + 1)); done
                ;;
        esac
    fi
    exit "$status"
}
trap cleanup_runtime EXIT

rotate_log() {
    file=$1
    [ -f "$file" ] || return 0
    size=$(wc -c < "$file" 2>/dev/null)
    if [ "${size:-0}" -gt 5242880 ]; then
        mv -f "$file" "$file.1"
        : > "$file"
        chmod 0600 "$file" "$file.1" 2>/dev/null || true
    fi
}

"$LAB/scripts/setup-cgroups.sh"

# Keep the GUAMP runtime's /run view private from SSH and Android services.
if ! grep -F " $BASE/run " /proc/self/mountinfo >/dev/null 2>&1; then
    "$BB" mount --bind "$RUN" "$BASE/run"
fi

SELF_NET=$(readlink /proc/self/ns/net)
INIT_NET=$(readlink /proc/1/ns/net)
[ -n "$SELF_NET" ] && [ "$SELF_NET" != "$INIT_NET" ] || {
    echo "ERROR: Lab network namespace is not isolated" >&2
    exit 1
}
/system/bin/ip link set lo up

CTD="$LAB/bin/containerd"
DOCKERD="$LAB/bin/dockerd"
CTD_SOCKET="$RUN/ctd/containerd.sock"
DOCKER_SOCKET="$RUN/docker.sock"

for p in $(pidof containerd 2>/dev/null || true); do
    exe=$(readlink "/proc/$p/exe" 2>/dev/null || true)
    cmd=$(tr '\000' ' ' < "/proc/$p/cmdline" 2>/dev/null || true)
    if [ "$exe" = "$CTD" ] && echo "$cmd" | grep -F "$LAB/config/containerd.toml" >/dev/null 2>&1; then
        containerd_pid=$p
        break
    fi
done

if [ -z "$containerd_pid" ]; then
    rotate_log "$LOGS/containerd.log"
    "$CTD" --config "$LAB/config/containerd.toml" > "$LOGS/containerd.log" 2>&1 &
    containerd_pid=$!
    CTD_OWNER=1
    echo "$containerd_pid" > "$RUN/containerd.pid"
    echo "START containerd pid=$containerd_pid"
else
    echo "ADOPT containerd pid=$containerd_pid"
fi

n=0
until [ -S "$CTD_SOCKET" ]; do
    kill -0 "$containerd_pid" 2>/dev/null || { echo "ERROR: containerd exited" >&2; exit 1; }
    n=$((n + 1))
    [ "$n" -lt 90 ] || { echo "ERROR: containerd socket timeout" >&2; exit 1; }
    sleep 1
done

dockerd_pid=
for p in $(pidof dockerd 2>/dev/null || true); do
    exe=$(readlink "/proc/$p/exe" 2>/dev/null || true)
    cmd=$(tr '\000' ' ' < "/proc/$p/cmdline" 2>/dev/null || true)
    if [ "$exe" = "$DOCKERD" ]; then
        case "$cmd" in
            *"--data-root=$LAB/docker"*"--host=unix://$DOCKER_SOCKET"*) dockerd_pid=$p; break ;;
            *) echo "ERROR: existing GUAMP dockerd has unexpected arguments pid=$p" >&2; exit 1 ;;
        esac
    else
        echo "ERROR: another dockerd process exists pid=$p exe=$exe" >&2
        exit 1
    fi
done

if [ -z "$dockerd_pid" ]; then
    rotate_log "$LOGS/dockerd.log"
    "$DOCKERD" \
        --containerd="$CTD_SOCKET" \
        --host="unix://$DOCKER_SOCKET" \
        --data-root="$LAB/docker" \
        --exec-root="$RUN/engine" \
        --pidfile="$RUN/dockerd.pid" \
        --storage-driver=overlay2 \
        --exec-opt native.cgroupdriver=cgroupfs \
        --cgroup-parent=/guamp-lab \
        --group=0 \
        --iptables=true \
        --ip6tables=false \
        --ip-forward=true \
        --ip-masq=true \
        --bridge=docker0 \
        --userland-proxy=true \
        --add-runtime="guamp=$LAB/bin/runc-guamp" \
        --default-runtime=guamp \
        --debug > "$LOGS/dockerd.log" 2>&1 &
    dockerd_pid=$!
    echo "START dockerd pid=$dockerd_pid"
else
    echo "ADOPT dockerd pid=$dockerd_pid"
fi

n=0
until "$BASE/bin/docker" -H "unix://$DOCKER_SOCKET" info >/dev/null 2>&1; do
    kill -0 "$dockerd_pid" 2>/dev/null || { echo "ERROR: dockerd exited" >&2; exit 1; }
    n=$((n + 1))
    [ "$n" -lt 120 ] || { echo "ERROR: Docker API timeout" >&2; exit 1; }
    sleep 1
done

root=$("$BASE/bin/docker" -H "unix://$DOCKER_SOCKET" info --format '{{.DockerRootDir}}')
[ "$root" = "$LAB/docker" ] || { echo "ERROR: Docker data-root mismatch: $root" >&2; exit 1; }
echo "GUAMP_DOCKER_READY pid=$dockerd_pid net=$SELF_NET root=$root"

# Keep this namespace and its daemon lifecycle anchored. On dockerd exit the
# supervisor can safely retry after this process has released its children.
if wait "$dockerd_pid"; then
    status=0
else
    status=$?
fi
echo "ERROR: dockerd exited status=$status"
exit 1
