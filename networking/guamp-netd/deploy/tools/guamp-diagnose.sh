#!/system/bin/sh
# Read-only GUAMP health summary; install under /data/adb/homeserver/bin.
BASE=/data/adb/homeserver
LAB="$BASE/lab"
DOCKER="$BASE/bin/docker"
SOCKET="$LAB/run/docker.sock"

section() { printf '\n===== %s =====\n' "$1"; }
section 'Android'
getprop ro.product.model
getprop ro.build.version.release
printf 'boot_completed='; getprop sys.boot_completed
printf 'selinux='; getenforce
printf 'uptime_seconds='; awk '{printf "%.0f\n", $1}' /proc/uptime
printf 'load='; cat /proc/loadavg

section 'Processes and namespaces'
for name in dropbear containerd dockerd guamp-netd; do
    pids=$(pidof "$name" 2>/dev/null)
    count=0
    for pid in $pids; do count=$((count+1)); done
    printf '%s count=%s pids=%s\n' "$name" "$count" "${pids:-none}"
    for pid in $pids; do
        printf '  pid=%s net=%s mnt=%s cgroup=%s\n' "$pid" \
            "$(readlink "/proc/$pid/ns/net" 2>/dev/null)" \
            "$(readlink "/proc/$pid/ns/mnt" 2>/dev/null)" \
            "$(cat "/proc/$pid/cgroup" 2>/dev/null | tail -1)"
    done
done

section 'Network'
ip -br addr 2>/dev/null
ip -4 route show table main 2>/dev/null
ip -4 rule show 2>/dev/null
ss -ltnup 2>/dev/null

section 'Docker GUAMP'
if [ -S "$SOCKET" ] && [ -x "$DOCKER" ]; then
    DOCKER_HOST="unix://$SOCKET" "$DOCKER" info --format 'root={{.DockerRootDir}} arch={{.Architecture}} containers={{.ContainersRunning}}'
    DOCKER_HOST="unix://$SOCKET" "$DOCKER" ps --format 'table {{.Names}}\t{{.Status}}\t{{.Ports}}'
else
    echo 'GUAMP Docker socket/CLI unavailable'
fi

section 'Memory and storage'
grep -E '^(MemTotal|MemAvailable|SwapTotal|SwapFree):' /proc/meminfo
df -h /data "$BASE" 2>/dev/null

section 'Temperature and CPU'
for path in /sys/class/power_supply/battery/temp /sys/class/thermal/thermal_zone*/temp; do
    [ -r "$path" ] || continue
    value=$(cat "$path" 2>/dev/null)
    [ -n "$value" ] && printf '%s=%s\n' "$path" "$value"
done
for path in /sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq /sys/devices/system/cpu/cpu0/cpufreq/scaling_max_freq; do
    [ -r "$path" ] && printf '%s=%s\n' "$path" "$(cat "$path" 2>/dev/null)"
done

section 'Recent logs'
for path in "$BASE/log/ssh-supervisor.log" "$LAB/log/guamp-supervisor.log" "$LAB/logs/guamp-netd.log"; do
    [ -r "$path" ] || continue
    echo "--- $path ---"
    tail -n 30 "$path"
done
