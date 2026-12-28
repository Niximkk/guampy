#!/system/bin/sh
# Build the Lab's hybrid cgroup view inside its private mount namespace.
set -eu

BASE=/data/adb/homeserver
BB=/data/adb/magisk/busybox
CG=/sys/fs/cgroup

SELF_NS=$(readlink /proc/self/ns/mnt)
INIT_NS=$(readlink /proc/1/ns/mnt)
[ -n "$SELF_NS" ] && [ "$SELF_NS" != "$INIT_NS" ] || {
    echo "ERROR: refusing cgroup changes outside the Lab mount namespace" >&2
    exit 1
}

"$BB" mount --make-rprivate /

if [ -f "$CG/unified/cgroup.controllers" ]; then
    # A prepared view is reusable only after verifying every expected mount.
    for path in cpu memory cpuset blkio cpuacct devices freezer unified; do
        [ -d "$CG/$path" ] || { echo "ERROR: incomplete cgroup view: $path" >&2; exit 1; }
    done
else
    [ -f "$CG/cgroup.controllers" ] || {
        echo "ERROR: original cgroup v2 hierarchy is absent" >&2
        exit 1
    }
    TMP="$BASE/tmp/cgroup-setup-$$"
    mkdir -p "$TMP"
    "$BB" mount -t tmpfs tmpfs "$TMP"
    mkdir -p "$TMP/unified"
    "$BB" mount --bind "$CG" "$TMP/unified"
    "$BB" mount -t tmpfs -o mode=0755 tmpfs "$CG"

    bind_controller() {
        mkdir -p "$CG/$2"
        "$BB" mount --bind "$1" "$CG/$2"
    }
    bind_controller /dev/cpuctl cpu
    bind_controller /dev/memcg memory
    bind_controller /dev/cpuset cpuset
    bind_controller /dev/blkio blkio
    bind_controller /acct cpuacct
    bind_controller "$TMP/unified" unified
    mkdir -p "$CG/devices" "$CG/freezer"
    "$BB" mount -t cgroup -o devices cgroup "$CG/devices"
    "$BB" mount -t cgroup -o freezer cgroup "$CG/freezer"
    "$BB" umount "$TMP/unified"
    "$BB" umount "$TMP"
    rmdir "$TMP"
fi

for item in \
    "$CG/cpu/cpu.cfs_quota_us" \
    "$CG/memory/memory.limit_in_bytes" \
    "$CG/cpuset/cpus" \
    "$CG/cpuacct/cpuacct.usage" \
    "$CG/devices/devices.list" \
    "$CG/unified/cgroup.controllers"; do
    [ -f "$item" ] || { echo "ERROR: required cgroup file missing: $item" >&2; exit 1; }
done

if grep -qw pids "$CG/unified/cgroup.controllers"; then
    if ! grep -qw pids "$CG/unified/cgroup.subtree_control"; then
        echo +pids > "$CG/unified/cgroup.subtree_control"
    fi
    mkdir -p "$CG/unified/guamp-lab"
    if ! grep -qw pids "$CG/unified/guamp-lab/cgroup.subtree_control"; then
        echo +pids > "$CG/unified/guamp-lab/cgroup.subtree_control"
    fi
else
    echo "ERROR: cgroup v2 pids controller is unavailable" >&2
    exit 1
fi

echo "GUAMP_CGROUPS_READY mnt=$SELF_NS"
