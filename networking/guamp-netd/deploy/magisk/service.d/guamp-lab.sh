#!/system/bin/sh
# GUAMP Lab boot supervisor. Install as /data/adb/service.d/guamp-lab.sh

BASE=/data/adb/homeserver/lab
RUN="$BASE/run"
LOG="$BASE/log/guamp-supervisor.log"
LOCK="$RUN/guamp-lab-supervisor.lock"
DOCKER="$BASE/../bin/docker"
NETD="$BASE/bin/guamp-netd"
NETD_PID="$RUN/guamp-netd.pid"
NETD_CONFIG="$BASE/config/netd.json"
DOCKER_SOCKET="$RUN/docker.sock"
PORTAINER_NAME=portainer
PORTAINER_DATA="$BASE/volumes/portainer/data"
PORTAINER_IMAGE_ID=sha256:5b0c0cb1f4373e274b2c481a69388e5513efd5b8ba4312785e7803646d418ed4
PORTAINER_LABEL=wlan0:9000:9000,lo:9000:9000,tailscale0:9000:9000
PORTAINER_PREVIOUS_LABEL=wlan0:9000:9000,lo:9000:9000
BB=/data/adb/magisk/busybox
RUNTIME_SCRIPT="$BASE/scripts/start-runtime.sh"
RUNTIME_PID="$RUN/runtime-launch.pid"
CTD_BIN="$BASE/bin/containerd"
DOCKERD_BIN="$BASE/bin/dockerd"
CTD_SOCKET="$RUN/ctd/containerd.sock"
HOST_VETH=guamp-host

mkdir -p "$RUN" "$BASE/log"
chmod 0700 "$RUN"

# mkdir is an atomic cross-process lock on Android. A stale lock is reclaimed
# only when its recorded PID is absent; the loop prevents concurrent runners.
while ! mkdir "$LOCK" 2>/dev/null; do
    oldpid=
    [ -r "$LOCK/pid" ] && oldpid=$(cat "$LOCK/pid" 2>/dev/null)
    case "$oldpid" in
        '')
            # The winner may still be recording its PID after mkdir.
            sleep 2
            if [ ! -s "$LOCK/pid" ]; then
                rm -rf "$LOCK" 2>/dev/null
            fi
            ;;
        *[!0-9]*)
            rm -rf "$LOCK" 2>/dev/null
            ;;
        *)
            oldcmdline=$(tr '\000' ' ' < "/proc/$oldpid/cmdline" 2>/dev/null)
            case "$oldcmdline" in
                *"/data/adb/service.d/guamp-lab.sh"*) ;;
                *) rm -rf "$LOCK" 2>/dev/null; continue ;;
            esac
            if ! kill -0 "$oldpid" 2>/dev/null; then
                rm -rf "$LOCK" 2>/dev/null
                continue
            fi
            ;;
    esac
    sleep 5
done
printf '%s\n' "$$" > "$LOCK/pid"

cleanup() {
    owner=
    [ -r "$LOCK/pid" ] && owner=$(cat "$LOCK/pid" 2>/dev/null)
    [ "$owner" = "$$" ] && rm -rf "$LOCK"
}
trap cleanup EXIT
trap 'cleanup; exit 0' INT TERM

log() {
    printf '%s %s\n' "$(date '+%Y-%m-%dT%H:%M:%S%z')" "$*" >> "$LOG"
}

# Keep a bounded log without depending on nonstandard Android tools.
rotate_log() {
    size=$(wc -c < "$LOG" 2>/dev/null)
    if [ "${size:-0}" -gt 1048576 ]; then
        mv "$LOG" "$LOG.1"
        : > "$LOG"
    fi
}

process_by_exe() {
    proc_name=$1
    wanted_exe=$2
    wanted_arg=$3
    for candidate in $(pidof "$proc_name" 2>/dev/null); do
        exe=$(readlink "/proc/$candidate/exe" 2>/dev/null)
        [ "$exe" = "$wanted_exe" ] || continue
        cmd=$(tr '\000' ' ' < "/proc/$candidate/cmdline" 2>/dev/null)
        case "$cmd" in *"$wanted_arg"*) echo "$candidate"; return 0 ;; esac
    done
    return 1
}

socket_has_live_kernel_entry() {
    grep -F "$1" /proc/net/unix >/dev/null 2>&1
}

remove_stale_socket() {
    socket=$1
    [ -e "$socket" ] || return 0
    [ -S "$socket" ] || { log "ERROR expected socket path is a non-socket: $socket"; return 1; }
    if socket_has_live_kernel_entry "$socket"; then
        log "WAIT socket still registered in current namespace: $socket"
        return 1
    fi
    rm -f "$socket" || { log "ERROR cannot remove stale socket $socket"; return 1; }
    log "REMOVE stale socket after daemon identity check path=$socket"
}

ensure_runtime() {
    [ -x "$RUNTIME_SCRIPT" ] || { log "ERROR persistent runtime script missing"; return 1; }
    dockerd_pid=$(process_by_exe dockerd "$DOCKERD_BIN" "--data-root=$BASE/docker" || true)
    any_dockerd=$(pidof dockerd 2>/dev/null || true)
    if [ -n "$any_dockerd" ] && [ -z "$dockerd_pid" ]; then
        log "ERROR foreign or mismatched dockerd is active; refusing another daemon"
        return 1
    fi
    if [ -n "$dockerd_pid" ]; then
        return 0
    fi

    # A pidfile is discarded only after checking whether that PID is live and
    # belongs to the exact Lab executable/arguments.
    for item in "$RUN/dockerd.pid" "$RUN/containerd.pid"; do
        [ -r "$item" ] || continue
        saved=$(cat "$item" 2>/dev/null)
        case "$saved" in ''|*[!0-9]*) rm -f "$item"; log "REMOVE malformed stale pidfile $item"; continue ;; esac
        if kill -0 "$saved" 2>/dev/null; then
            case "$item" in
                *dockerd.pid) expected_bin=$DOCKERD_BIN; expected_arg="--data-root=$BASE/docker" ;;
                *) expected_bin=$CTD_BIN; expected_arg="$BASE/config/containerd.toml" ;;
            esac
            saved_exe=$(readlink "/proc/$saved/exe" 2>/dev/null)
            saved_cmd=$(tr '\000' ' ' < "/proc/$saved/cmdline" 2>/dev/null)
            if [ "$saved_exe" = "$expected_bin" ]; then
                case "$saved_cmd" in
                    *"$expected_arg"*)
                        case "$item" in
                            *dockerd.pid) log "WAIT verified Lab dockerd is active pid=$saved"; return 1 ;;
                            *) continue ;;
                        esac
                        ;;
                esac
            fi
        fi
        rm -f "$item"
        log "REMOVE stale pidfile after PID/executable check path=$item pid=$saved"
    done

    if [ -n "$(pidof containerd 2>/dev/null)" ] &&
       [ -z "$(process_by_exe containerd "$CTD_BIN" "$BASE/config/containerd.toml" || true)" ]; then
        log "ERROR foreign or mismatched containerd is active; refusing another daemon"
        return 1
    fi
    ctd_pid=$(process_by_exe containerd "$CTD_BIN" "$BASE/config/containerd.toml" || true)
    if [ -z "$ctd_pid" ]; then
        remove_stale_socket "$CTD_SOCKET" || return 1
    fi
    remove_stale_socket "$DOCKER_SOCKET" || return 1

    runtime_pid=
    [ -r "$RUNTIME_PID" ] && runtime_pid=$(cat "$RUNTIME_PID" 2>/dev/null)
    case "$runtime_pid" in
        ''|*[!0-9]*) runtime_pid= ;;
        *)
            if kill -0 "$runtime_pid" 2>/dev/null; then
                runtime_cmd=$(tr '\000' ' ' < "/proc/$runtime_pid/cmdline" 2>/dev/null)
                case "$runtime_cmd" in *"$RUNTIME_SCRIPT"*) log "WAIT runtime startup already active pid=$runtime_pid"; return 1 ;; esac
            fi
            rm -f "$RUNTIME_PID"
            ;;
    esac
    if [ -n "$ctd_pid" ]; then
        host_mnt=$(readlink /proc/1/ns/mnt 2>/dev/null)
        ctd_mnt=$(readlink "/proc/$ctd_pid/ns/mnt" 2>/dev/null)
        host_net=$(readlink /proc/1/ns/net 2>/dev/null)
        ctd_net=$(readlink "/proc/$ctd_pid/ns/net" 2>/dev/null)
        if [ -z "$ctd_mnt" ] || [ -z "$ctd_net" ] || [ "$ctd_mnt" = "$host_mnt" ] || [ "$ctd_net" = "$host_net" ]; then
            log "ERROR active containerd is not in an isolated Lab namespace pid=$ctd_pid"
            return 1
        fi
        log "START runtime in active containerd namespaces pid=$ctd_pid mnt=$ctd_mnt net=$ctd_net"
        "$BB" nsenter -t "$ctd_pid" -m -n /system/bin/sh "$RUNTIME_SCRIPT" >> "$LOG" 2>&1 &
    else
        log "START isolated Lab runtime namespaces"
        "$BB" unshare -m -n --propagation private /system/bin/sh "$RUNTIME_SCRIPT" >> "$LOG" 2>&1 &
    fi
    runtime_pid=$!
    printf '%s\n' "$runtime_pid" > "$RUNTIME_PID"
    chmod 0600 "$RUNTIME_PID"
    sleep 1
    if ! kill -0 "$runtime_pid" 2>/dev/null; then
        rm -f "$RUNTIME_PID"
        log "ERROR isolated runtime launcher exited during startup"
        return 1
    fi
    log "START runtime launcher pid=$runtime_pid"
    return 1
}

ensure_network() {
    if [ -n "$(process_by_exe guamp-netd "$NETD" "serve" || true)" ]; then
        return 0
    fi
    if ! ip link show "$HOST_VETH" >/dev/null 2>&1; then
        log "REPAIR missing GUAMP uplink VETH; running validated netd setup"
        "$NETD" -config "$NETD_CONFIG" setup >> "$LOG" 2>&1 || {
            log "ERROR GUAMP uplink setup failed; supervisor will retry"
            return 1
        }
        ip link show "$HOST_VETH" >/dev/null 2>&1 || {
            log "ERROR GUAMP setup returned without host VETH"
            return 1
        }
    else
        "$NETD" -config "$NETD_CONFIG" preflight >> "$LOG" 2>&1 || {
            log "ERROR existing GUAMP uplink failed preflight; refusing blind setup"
            return 1
        }
    fi
    return 0
}

start_services() {
    if ! DOCKER_HOST="unix://$DOCKER_SOCKET" "$DOCKER" info >/dev/null 2>&1; then
        ensure_runtime || return 1
        log "WAIT Lab Docker API startup"
        return 1
    fi
    lab_pid=
    [ -r "$BASE/run/dockerd.pid" ] && lab_pid=$(cat "$BASE/run/dockerd.pid" 2>/dev/null)
    case "$lab_pid" in
        ''|*[!0-9]*) log "WAIT Lab dockerd pidfile unavailable"; return 1 ;;
    esac
    if ! kill -0 "$lab_pid" 2>/dev/null; then
        log "WAIT Lab dockerd process $lab_pid unavailable"
        return 1
    fi
    cmdline=$(tr '\000' ' ' < "/proc/$lab_pid/cmdline" 2>/dev/null)
    case "$cmdline" in
        *"--data-root=$BASE/docker"*) ;;
        *) log "ERROR Lab dockerd data-root argument mismatch pid=$lab_pid"; return 1 ;;
    esac
    case "$cmdline" in
        *"--host=unix://$DOCKER_SOCKET"*) ;;
        *) log "ERROR Lab dockerd socket argument mismatch pid=$lab_pid"; return 1 ;;
    esac
    lab_netns=$(readlink "/proc/$lab_pid/ns/net" 2>/dev/null)
    host_netns=$(readlink /proc/1/ns/net 2>/dev/null)
    if [ -z "$lab_netns" ] || [ -z "$host_netns" ] || [ "$lab_netns" = "$host_netns" ]; then
        log "ERROR Lab dockerd network namespace is not isolated pid=$lab_pid"
        return 1
    fi
    info_root=$(DOCKER_HOST="unix://$DOCKER_SOCKET" "$DOCKER" info --format '{{.DockerRootDir}}' 2>/dev/null) || {
        log "WAIT Lab Docker API unavailable"; return 1;
    }
    [ "$info_root" = "$BASE/docker" ] || {
        log "ERROR Lab Docker data-root mismatch value=$info_root"; return 1;
    }
    ensure_network || return 1
    if [ -x "$NETD" ] && [ -r "$NETD_CONFIG" ]; then
        netdpid=
        [ -r "$NETD_PID" ] && netdpid=$(cat "$NETD_PID" 2>/dev/null)
        case "$netdpid" in
            ''|*[!0-9]*) netdpid= ;;
        esac
        if [ -n "$netdpid" ]; then
            netdcmdline=$(tr '\000' ' ' < "/proc/$netdpid/cmdline" 2>/dev/null)
            case "$netdcmdline" in
                *"$NETD_CONFIG"*" serve"*) ;;
                *) netdpid= ;;
            esac
        fi
        if [ -z "$netdpid" ] || ! kill -0 "$netdpid" 2>/dev/null; then
            netdpid=
            for candidate in $(pidof guamp-netd 2>/dev/null); do
                candidate_cmdline=$(tr '\000' ' ' < "/proc/$candidate/cmdline" 2>/dev/null)
                case "$candidate_cmdline" in
                    *"$NETD_CONFIG"*" serve"*) netdpid=$candidate; break ;;
                esac
            done
            if [ -n "$netdpid" ]; then
                printf '%s\n' "$netdpid" > "$NETD_PID"
                log "ADOPT existing guamp-netd pid=$netdpid"
            else
                rm -f "$NETD_PID"
                "$NETD" -config "$NETD_CONFIG" serve >> "$LOG" 2>&1 &
                netdpid=$!
                printf '%s\n' "$netdpid" > "$NETD_PID"
                log "START guamp-netd pid=$netdpid"
            fi
        fi
    else
        log "ERROR GUAMP netd binary or config missing"
        return 1
    fi
    docker_host="unix://$DOCKER_SOCKET"
    if ! DOCKER_HOST="$docker_host" "$DOCKER" inspect "$PORTAINER_NAME" >/dev/null 2>&1; then
        if DOCKER_HOST="$docker_host" "$DOCKER" inspect guamp-lab-portainer >/dev/null 2>&1; then
            log "ERROR legacy Compose Portainer still exists; refusing duplicate creation"
            return 1
        fi
        DOCKER_HOST="$docker_host" "$DOCKER" image inspect "$PORTAINER_IMAGE_ID" >/dev/null 2>&1 || {
            log "ERROR pinned ARM64 Portainer image missing: $PORTAINER_IMAGE_ID"; return 1;
        }
        mkdir -p "$PORTAINER_DATA" || { log "ERROR Portainer data directory unavailable"; return 1; }
        DOCKER_HOST="$docker_host" "$DOCKER" run -d --name "$PORTAINER_NAME" \
            --restart unless-stopped --network bridge --expose 9000/tcp \
            --label "net.guamp.publish.tcp.interface=$PORTAINER_LABEL" \
            -v "$DOCKER_SOCKET:/var/run/docker.sock" \
            -v "$PORTAINER_DATA:/data" "$PORTAINER_IMAGE_ID" >> "$LOG" 2>&1 || {
            log "ERROR standalone Portainer creation failed"; return 1;
        }
        log "CREATE standalone Portainer using pinned image $PORTAINER_IMAGE_ID"
    fi
    actual_restart=$(DOCKER_HOST="$docker_host" "$DOCKER" inspect "$PORTAINER_NAME" --format '{{.HostConfig.RestartPolicy.Name}}' 2>/dev/null)
    actual_network=$(DOCKER_HOST="$docker_host" "$DOCKER" inspect "$PORTAINER_NAME" --format '{{.HostConfig.NetworkMode}}' 2>/dev/null)
    actual_label=$(DOCKER_HOST="$docker_host" "$DOCKER" inspect "$PORTAINER_NAME" --format '{{index .Config.Labels "net.guamp.publish.tcp.interface"}}' 2>/dev/null)
    actual_legacy_label=$(DOCKER_HOST="$docker_host" "$DOCKER" inspect "$PORTAINER_NAME" --format '{{index .Config.Labels "net.guamp.publish.tcp"}}' 2>/dev/null)
    actual_mounts=$(DOCKER_HOST="$docker_host" "$DOCKER" inspect "$PORTAINER_NAME" --format '{{range .Mounts}}{{.Source}}={{.Destination}};{{end}}' 2>/dev/null)
    compose_project=$(DOCKER_HOST="$docker_host" "$DOCKER" inspect "$PORTAINER_NAME" --format '{{index .Config.Labels "com.docker.compose.project"}}' 2>/dev/null)
    [ "$actual_restart" = unless-stopped ] && [ "$actual_network" = bridge ] && [ -z "$compose_project" ] || {
        log "ERROR standalone Portainer configuration mismatch; refusing mutation"
        return 1
    }
    case "$actual_mounts" in
        *"$DOCKER_SOCKET=/var/run/docker.sock;"*"$PORTAINER_DATA=/data;"*|*"$PORTAINER_DATA=/data;"*"$DOCKER_SOCKET=/var/run/docker.sock;"*) ;;
        *) log "ERROR standalone Portainer mounts mismatch; refusing mutation"; return 1 ;;
    esac
    if [ "$actual_label" != "$PORTAINER_LABEL" ]; then
        case "$actual_label" in
            "$PORTAINER_PREVIOUS_LABEL") ;;
            "")
                case "$actual_legacy_label" in
                    *:9000:9000) ;;
                    *) log "ERROR standalone Portainer publication label mismatch; refusing mutation"; return 1 ;;
                esac
                ;;
            *) log "ERROR standalone Portainer publication label mismatch; refusing mutation"; return 1 ;;
        esac
        log "MIGRATE standalone Portainer publication label; preserve /data bind"
        DOCKER_HOST="$docker_host" "$DOCKER" stop "$PORTAINER_NAME" >> "$LOG" 2>&1 || {
            log "ERROR standalone Portainer stop failed during label migration"; return 1;
        }
        DOCKER_HOST="$docker_host" "$DOCKER" rm "$PORTAINER_NAME" >> "$LOG" 2>&1 || {
            log "ERROR standalone Portainer remove failed during label migration"; return 1;
        }
        DOCKER_HOST="$docker_host" "$DOCKER" run -d --name "$PORTAINER_NAME" \
            --restart unless-stopped --network bridge --expose 9000/tcp \
            --label "net.guamp.publish.tcp.interface=$PORTAINER_LABEL" \
            -v "$DOCKER_SOCKET:/var/run/docker.sock" \
            -v "$PORTAINER_DATA:/data" "$PORTAINER_IMAGE_ID" >> "$LOG" 2>&1 || {
            log "ERROR standalone Portainer recreation failed during label migration"; return 1;
        }
        log "RECREATE standalone Portainer with dynamic tailnet publication; /data bind preserved"
    fi
    running=$(DOCKER_HOST="$docker_host" "$DOCKER" inspect "$PORTAINER_NAME" --format '{{.State.Running}}' 2>/dev/null)
    if [ "$running" != true ]; then
        DOCKER_HOST="$docker_host" "$DOCKER" start "$PORTAINER_NAME" >> "$LOG" 2>&1 || {
            log "ERROR standalone Portainer start failed"; return 1;
        }
        log "START standalone Portainer"
    fi
    log "OK infrastructure and standalone Portainer reconciliation complete"
    return 0
}

log "START supervisor pid=$$"
while :; do
    rotate_log
    start_services || true
    sleep 15
done
