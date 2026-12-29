#!/usr/bin/env bash
set -euo pipefail
ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
: "${GUAMP_KERNEL_SRC:?Set GUAMP_KERNEL_SRC to a clean kernel checkout}"
expected=e033be89f350fffc8e3d8fe1f18030c97cbf46a0
actual=$(git -C "$GUAMP_KERNEL_SRC" rev-parse HEAD)
[[ "$actual" == "$expected" ]] || { echo "kernel revision mismatch: $actual" >&2; exit 1; }
patch="$ROOT/kernel/patches/0001-nfs-readpage-callback-type.patch"
if git -C "$GUAMP_KERNEL_SRC" apply --reverse --check "$patch" >/dev/null 2>&1; then
  echo "kernel patch already applied"
else
  git -C "$GUAMP_KERNEL_SRC" apply --check "$patch"
  git -C "$GUAMP_KERNEL_SRC" apply "$patch"
  echo "kernel patch applied"
fi

# Motorola keeps camera/display/video techpacks in independent repositories.
# The kernel root ignores techpack/ in Git; do not mistake these required
# source trees for disposable build output.
for spec in \
  'camera:techpack-camera:1a102bb84d559881cbb182ee2aed4ac1267ba8b0' \
  'display:techpack-display:546e69c54aeaf1306ab5c307084d6b345b648c87' \
  'video:techpack-video:45075fe28891953b493eeea4eacc6200bb6ff026'; do
  IFS=: read -r target sibling revision <<<"$spec"
  varname="GUAMP_TECHPACK_$(printf '%s' "$target" | tr '[:lower:]' '[:upper:]')"
  source=${!varname:-}
  if [[ -z $source ]]; then
    source="$(dirname -- "$GUAMP_KERNEL_SRC")/$sibling"
  fi
  [[ -d $source/.git || -f $source/.git ]] || {
    echo "missing pinned Motorola techpack source: $source" >&2
    exit 1
  }
  actual=$(git -C "$source" rev-parse HEAD)
  [[ $actual == "$revision" ]] || {
    echo "techpack $target revision mismatch: expected $revision, got $actual" >&2
    exit 1
  }
  dest="$GUAMP_KERNEL_SRC/techpack/$target"
  if [[ -L $dest ]]; then
    [[ $(readlink -f -- "$dest") == $(readlink -f -- "$source") ]] || {
      echo "techpack symlink points elsewhere: $dest" >&2
      exit 1
    }
    rm -- "$dest"
  fi
  if [[ -e $dest ]]; then
    [[ -d $dest/.git || -f $dest/.git ]] || {
      echo "refusing to replace non-Git techpack path: $dest" >&2
      exit 1
    }
    installed=$(git -C "$dest" rev-parse HEAD)
    [[ $installed == "$revision" ]] || {
      echo "existing techpack $target has wrong revision: $installed" >&2
      exit 1
    }
  else
    git clone --no-checkout "$source" "$dest"
    git -C "$dest" checkout --detach "$revision"
  fi
  echo "techpack $target: $actual"
done
