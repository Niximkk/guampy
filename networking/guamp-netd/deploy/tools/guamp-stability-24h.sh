#!/system/bin/sh
# Non-destructive 24-hour sampler. Run in foreground or under nohup.
BASE=/data/adb/homeserver
LOG="$BASE/log/guamp-stability-24h.log"
DOCKER="$BASE/bin/docker"
SOCKET="$BASE/lab/run/docker.sock"
SAMPLES=288
INTERVAL=300

mkdir -p "$BASE/log"
umask 077
: >> "$LOG"
chmod 0600 "$LOG"
log() { printf '%s %s\n' "$(date '+%Y-%m-%dT%H:%M:%S%z')" "$*" >> "$LOG"; }

sample=1
while [ "$sample" -le "$SAMPLES" ]; do
    size=$(wc -c < "$LOG" 2>/dev/null)
    if [ "${size:-0}" -gt 1048576 ]; then mv -f "$LOG" "$LOG.1"; : > "$LOG"; chmod 0600 "$LOG"; fi
    uptime=$(awk '{print int($1)}' /proc/uptime 2>/dev/null)
    line="sample=$sample uptime=${uptime:-unknown}"
    for name in dropbear containerd dockerd guamp-netd; do
        pids=$(pidof "$name" 2>/dev/null)
        count=0; for pid in $pids; do count=$((count+1)); done
        line="$line $name=$count"
    done
    if [ -S "$SOCKET" ] && [ -x "$DOCKER" ]; then
        running=$(DOCKER_HOST="unix://$SOCKET" "$DOCKER" info --format '{{.ContainersRunning}}' 2>/dev/null)
        line="$line docker_api=ok containers_running=${running:-unknown}"
    else
        line="$line docker_api=unavailable"
    fi
    line="$line selinux=$(getenforce 2>/dev/null) wlan=$(ip -4 -o addr show dev wlan0 2>/dev/null | awk '{print $4; exit}')"
    log "$line"
    sample=$((sample+1))
    [ "$sample" -gt "$SAMPLES" ] && break
    sleep "$INTERVAL"
done
log '24-hour sampling complete'
