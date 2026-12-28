#!/system/bin/sh
# Independent native Android SSH supervisor. Install under /data/adb/service.d.

BASE=/data/adb/homeserver
SSH="$BASE/ssh"
BIN="$SSH/bin/dropbear"
KEYGEN="$SSH/bin/dropbearkey"
HOSTKEY="$SSH/host_ed25519"
AUTHORIZED="$SSH/authorized_keys"
PASSWORD_HASH="$SSH/password.pbkdf2"
RUN="$BASE/run"
LOG="$BASE/log/ssh-supervisor.log"
LOCK="$RUN/guamp-ssh-supervisor.lock"
PIDFILE="$RUN/guamp-ssh.pid"
IPFILE="$RUN/guamp-ssh.ip"
PORT=8022
LAN_IF=wlan0
CHILD=
CHILD_IP=

mkdir -p "$RUN" "$BASE/log" "$SSH" "$SSH/bin" "$SSH/home"
chmod 0700 "$RUN" "$SSH" "$SSH/home"
chmod 0755 "$SSH/bin"
touch "$LOG"
chmod 0600 "$LOG"
# Android/Magisk can launch service scripts with an invalid 07022 umask.
# Keep child sessions and SCP file creation within normal, restrictive modes.
umask 077

# Atomic lock prevents duplicate Magisk service instances. Reclaim only a
# lock whose PID is absent or is not this service script.
while ! mkdir "$LOCK" 2>/dev/null; do
    oldpid=
    [ -r "$LOCK/pid" ] && oldpid=$(cat "$LOCK/pid" 2>/dev/null)
    case "$oldpid" in
        ''|*[!0-9]*)
            sleep 2
            if [ ! -s "$LOCK/pid" ]; then rm -rf "$LOCK" 2>/dev/null; fi
            ;;
        *)
            oldcmd=$(tr '\000' ' ' < "/proc/$oldpid/cmdline" 2>/dev/null)
            case "$oldcmd" in
                *"/data/adb/service.d/guamp-ssh.sh"*) ;;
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

log() {
    printf '%s %s\n' "$(date '+%Y-%m-%dT%H:%M:%S%z')" "$*" >> "$LOG"
}

rotate_log() {
    size=$(wc -c < "$LOG" 2>/dev/null)
    if [ "${size:-0}" -gt 524288 ]; then
        mv -f "$LOG" "$LOG.1"
        : > "$LOG"
        chmod 0600 "$LOG" "$LOG.1" 2>/dev/null
    fi
}

is_our_process() {
    p=$1
    [ -n "$p" ] && kill -0 "$p" 2>/dev/null || return 1
    exe=$(readlink "/proc/$p/exe" 2>/dev/null)
    [ "$exe" = "$BIN" ]
}

has_unmanaged_dropbear() {
    for p in $(pidof dropbear 2>/dev/null); do
        if is_our_process "$p"; then
            return 0
        fi
    done
    return 1
}

load_child() {
    saved=
    [ -r "$PIDFILE" ] && saved=$(cat "$PIDFILE" 2>/dev/null)
    case "$saved" in ''|*[!0-9]*) return 1 ;; esac
    is_our_process "$saved" || return 1
    CHILD=$saved
    CHILD_IP=
    [ -r "$IPFILE" ] && CHILD_IP=$(cat "$IPFILE" 2>/dev/null)
    return 0
}

stop_child() {
    [ -n "$CHILD" ] || return 0
    if is_our_process "$CHILD"; then
        kill -TERM "$CHILD" 2>/dev/null
        wait "$CHILD" 2>/dev/null
    fi
    rm -f "$PIDFILE" "$IPFILE"
    log "STOP dropbear pid=$CHILD"
    CHILD=
    CHILD_IP=
}

cleanup() {
    stop_child
    owner=
    [ -r "$LOCK/pid" ] && owner=$(cat "$LOCK/pid" 2>/dev/null)
    [ "$owner" = "$$" ] && rm -rf "$LOCK"
}
trap cleanup EXIT
trap 'cleanup; exit 0' INT TERM

detect_lan_ip() {
    ip -4 -o addr show dev "$LAN_IF" scope global 2>/dev/null |
        awk '{ split($4, a, "/"); print a[1]; exit }'
}

is_private_ipv4() {
    address=$1
    case "$address" in
        10.*|192.168.*) return 0 ;;
        172.*)
            second=${address#172.}
            second=${second%%.*}
            case "$second" in ''|*[!0-9]*) return 1 ;; esac
            [ "$second" -ge 16 ] && [ "$second" -le 31 ]
            return ;;
    esac
    return 1
}

valid_authorized_keys() {
    [ -s "$AUTHORIZED" ] || return 1
    grep -Eq '^(ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp(256|384|521)) ' "$AUTHORIZED"
}

valid_password_hash() {
    [ -f "$PASSWORD_HASH" ] && [ -s "$PASSWORD_HASH" ] || return 1
    [ "$(stat -c %u "$PASSWORD_HASH" 2>/dev/null)" = 0 ] || return 1
    mode=$(stat -c %a "$PASSWORD_HASH" 2>/dev/null)
    [ "$mode" = 600 ] || return 1
    grep -Eq '^v1\$210000\$[0-9a-f]{32}\$[0-9a-f]{64}$' "$PASSWORD_HASH"
}

valid_credentials() {
    valid_password_hash || valid_authorized_keys
}

log "START supervisor pid=$$ independent of Docker and GUAMP"
last_wait=
while :; do
    rotate_log

    lan_ip=$(detect_lan_ip)
    if ! is_private_ipv4 "$lan_ip"; then lan_ip=; fi

    if [ -z "$lan_ip" ]; then
        if [ -n "$CHILD" ]; then stop_child; fi
        if [ "$last_wait" != network ]; then log "WAIT $LAN_IF has no RFC1918 private IPv4 address"; last_wait=network; fi
        sleep 5
        continue
    fi

    if [ ! -x "$BIN" ] || [ ! -x "$KEYGEN" ]; then
        if [ -n "$CHILD" ]; then stop_child; fi
        if [ "$last_wait" != binary ]; then log "ERROR Dropbear binaries missing under $SSH/bin"; last_wait=binary; fi
        sleep 5
        continue
    fi

    if ! valid_credentials; then
        if [ -n "$CHILD" ]; then stop_child; fi
        if [ "$last_wait" != credentials ]; then log "WAIT for password hash or authorized_keys"; last_wait=credentials; fi
        sleep 5
        continue
    fi

    if [ ! -s "$HOSTKEY" ]; then
        "$KEYGEN" -t ed25519 -f "$HOSTKEY" >> "$LOG" 2>&1 || {
            log "ERROR could not create persistent Ed25519 host key"
            sleep 5
            continue
        }
        chown 0:0 "$HOSTKEY" 2>/dev/null
        chmod 0600 "$HOSTKEY"
        log "CREATE persistent Ed25519 host key"
    fi

    if [ -n "$CHILD" ] && is_our_process "$CHILD"; then
        if [ "$CHILD_IP" = "$lan_ip" ]; then
            last_wait=
            sleep 5
            continue
        fi
        stop_child
    else
        CHILD=
        if load_child; then
            if [ "$CHILD_IP" = "$lan_ip" ]; then
                log "ADOPT dropbear pid=$CHILD address=$lan_ip"
                last_wait=
                sleep 5
                continue
            fi
            stop_child
        else
            rm -f "$PIDFILE" "$IPFILE"
        fi
    fi

    if has_unmanaged_dropbear; then
        if [ "$last_wait" != foreign ]; then log "ERROR unmanaged Dropbear process detected; refusing duplicate"; last_wait=foreign; fi
        sleep 5
        continue
    fi

    # Bind only the current private wlan0 address and loopback. A DHCP/Wi-Fi
    # change restarts this listener; cellular, hotspot and wildcard binds stay closed.
    "$BIN" -F -p "$lan_ip:$PORT" -p "127.0.0.1:$PORT" -D "$SSH" -r "$HOSTKEY" -P "$PIDFILE" -K 60 -T 3 >/dev/null 2>&1 &
    CHILD=$!
    CHILD_IP=$lan_ip
    printf '%s\n' "$CHILD_IP" > "$IPFILE"
    printf '%s\n' "$CHILD" > "$PIDFILE"
    chown 0:0 "$PIDFILE" "$IPFILE" 2>/dev/null
    chmod 0600 "$PIDFILE" "$IPFILE"
    sleep 1
    if is_our_process "$CHILD"; then
        log "START dropbear pid=$CHILD address=$lan_ip port=$PORT"
        last_wait=
    else
        wait "$CHILD" 2>/dev/null
        log "ERROR dropbear exited during startup address=$lan_ip"
        CHILD=
        CHILD_IP=
        rm -f "$PIDFILE" "$IPFILE"
        sleep 5
    fi
done
