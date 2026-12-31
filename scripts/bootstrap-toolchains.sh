#!/usr/bin/env bash
set -euo pipefail
[[ $(uname -s) == Linux && $(uname -m) == x86_64 ]] || { echo "error: pinned bootstrap artifacts require a Linux x86_64 host (native Linux or WSL2)" >&2; exit 3; }
cache=${HOME}/.cache/guampy/toolchains
download=0
only=all
while (($#)); do
  case $1 in
    --dir) (($# >= 2)) || { echo "error: --dir needs a path" >&2; exit 2; }; cache=$2; shift 2 ;;
    --download) download=1; shift ;;
    --only) (($# >= 2)) || { echo "error: --only needs a component" >&2; exit 2; }; only=$2; shift 2 ;;
    -h|--help) echo "Usage: scripts/bootstrap-toolchains.sh [--dir PATH] [--download] [--only go1.22.11|go1.26.4|ndk-r21e|zig-0.13.0]"; echo "Default only verifies cached archives; --download fetches checksum-pinned Go 1.22.11, Go 1.26.4, Android NDK r21e, and Zig 0.13.0."; exit 0 ;;
    *) echo "error: unknown option: $1" >&2; exit 2 ;;
  esac
done
mkdir -p "$cache"
fetch_verify() {
  local file=$1 url=$2 expected=$3 target="$cache/$1" tmp
  if [[ ! -f $target && $download -eq 1 ]]; then
    command -v curl >/dev/null || { echo "error: curl required for --download" >&2; return 3; }
    tmp="$target.part.$$"
    if ! curl --fail --location --retry 3 --output "$tmp" "$url"; then
      rm -f -- "$tmp"
      return 3
    fi
    if ! echo "$expected  $tmp" | sha256sum --check --status; then
      echo "error: checksum mismatch for $file" >&2
      rm -f -- "$tmp"
      return 3
    fi
    if ! mv -- "$tmp" "$target"; then rm -f -- "$tmp"; return 3; fi
  fi
  if [[ ! -f $target ]]; then echo "MISSING $target (run with --download or place verified archive there)"; return 3; fi
  echo "$expected  $target" | sha256sum --check --status || { echo "INVALID checksum: $target" >&2; return 3; }
  echo "VERIFIED $file"
}
status=0
[[ $only == all || $only == go1.22.11 || $only == go1.26.4 || $only == ndk-r21e || $only == zig-0.13.0 ]] || { echo "error: unsupported bootstrap component: $only" >&2; exit 2; }
if [[ $only == all || $only == go1.22.11 ]]; then fetch_verify go1.22.11.linux-amd64.tar.gz https://go.dev/dl/go1.22.11.linux-amd64.tar.gz 0fc88d966d33896384fbde56e9a8d80a305dc17a9f48f1832e061724b1719991 || status=$?; fi
if [[ $only == all || $only == go1.26.4 ]]; then fetch_verify go1.26.4.linux-amd64.tar.gz https://go.dev/dl/go1.26.4.linux-amd64.tar.gz 1153d3d50e0ac764b447adfe05c2bcf08e889d42a02e0fe0259bd47f6733ad7f || status=$?; fi
if [[ $only == all || $only == ndk-r21e ]]; then fetch_verify android-ndk-r21e-linux-x86_64.zip https://dl.google.com/android/repository/android-ndk-r21e-linux-x86_64.zip ad7ce5467e18d40050dc51b8e7affc3e635c85bd8c59be62de32352328ed467e || status=$?; fi
zig_archive=zig-linux-x86_64-0.13.0.tar.xz
if [[ $only == all || $only == zig-0.13.0 ]]; then fetch_verify "$zig_archive" https://ziglang.org/download/0.13.0/zig-linux-x86_64-0.13.0.tar.xz d45312e61ebcc48032b77bc4cf7fd6915c11fa16e4aad116b66c9468211230ea || status=$?; fi
zig_dir="$cache/zig-0.13.0"
if [[ ($only == all || $only == zig-0.13.0) && -x $zig_dir/zig ]]; then
  [[ $($zig_dir/zig version) == 0.13.0 ]] || { echo "INVALID Zig installation: $zig_dir" >&2; status=3; }
elif [[ ($only == all || $only == zig-0.13.0) && -f $cache/$zig_archive ]] && echo "d45312e61ebcc48032b77bc4cf7fd6915c11fa16e4aad116b66c9468211230ea  $cache/$zig_archive" | sha256sum --check --status; then
  extract=$(mktemp -d "$cache/.zig-0.13.0.XXXXXX")
  trap 'rm -rf -- "${extract:-}"' EXIT
  tar -xJf "$cache/$zig_archive" --strip-components=1 -C "$extract"
  if [[ $($extract/zig version) != 0.13.0 ]]; then
    echo "Zig archive did not contain 0.13.0" >&2
    status=3
  elif [[ -e $zig_dir ]]; then
    echo "Zig destination already exists: $zig_dir" >&2
    status=3
  else
    mv -- "$extract" "$zig_dir"
  fi
fi
echo "CLANG: use the verified archive listed in docs/reproducibility/CHECKSUMS.sha256; acquisition URL was not preserved in evidence."
echo "BLOCKED: Magisk ONDK r29.3 has no recovered authoritative archive checksum; its pinned Magisk build.py download is not checksum-verifiable here."
exit "$status"
