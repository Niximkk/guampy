#!/usr/bin/env bash
set -euo pipefail
ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
check_repo() {
  local path=$1 expected=$2 label=$3 actual
  actual=$(git -C "$path" rev-parse HEAD)
  [[ "$actual" == "$expected" ]] || { echo "$label: expected $expected, got $actual" >&2; exit 1; }
  echo "$label: $actual"
}
: "${GUAMP_KERNEL_SRC:?Set GUAMP_KERNEL_SRC}"
: "${GUAMP_MOBY_SRC:?Set GUAMP_MOBY_SRC}"
: "${GUAMP_CONTAINERD_SRC:?Set GUAMP_CONTAINERD_SRC}"
: "${GUAMP_RUNC_SRC:?Set GUAMP_RUNC_SRC}"
check_repo "$GUAMP_KERNEL_SRC" e033be89f350fffc8e3d8fe1f18030c97cbf46a0 kernel
check_repo "$GUAMP_MOBY_SRC" 4c9b3b011ae4c30145a7b344c870bdda01b454e2 moby
check_repo "$GUAMP_CONTAINERD_SRC" bcc810d6b9066471b0b6fa75f557a15a1cbf31bb containerd
check_repo "$GUAMP_RUNC_SRC" 6c52b3fc541fb26fe8c374d5f58112a0a5dbda66 runc
"$ROOT/scripts/prepare-kernel-source.sh"
"$ROOT/scripts/apply-runtime-patches.sh" "$GUAMP_MOBY_SRC" "$GUAMP_CONTAINERD_SRC" "$GUAMP_RUNC_SRC"
