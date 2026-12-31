#!/usr/bin/env bash
set -euo pipefail
ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)

[[ $(uname -s) == Linux && $(uname -m) == x86_64 ]] || {
  echo "error: pinned host toolchains require Linux x86_64 (native Linux or WSL2)" >&2
  exit 3
}

cache=${HOME}/.cache/guampy/toolchains
sdk_dir=""
download=0
only=all
while (($#)); do
  case $1 in
    --dir) (($# >= 2)) || { echo "error: --dir needs a path" >&2; exit 2; }; cache=$2; shift 2 ;;
    --sdk-dir) (($# >= 2)) || { echo "error: --sdk-dir needs a path" >&2; exit 2; }; sdk_dir=$2; shift 2 ;;
    --download) download=1; shift ;;
    --only) (($# >= 2)) || { echo "error: --only needs a component" >&2; exit 2; }; only=$2; shift 2 ;;
    -h|--help)
      cat <<'EOF'
Usage: scripts/bootstrap-toolchains.sh [--dir PATH] [--sdk-dir PATH] [--download]
       [--only COMPONENT]

Components: go1.22.11, go1.26.4, ndk-r21e, zig-0.13.0,
            clang-r383902b, ondk-r29.3, all (default).
Without --download, existing archives are verified and missing ones are errors.
With --download, official pinned archives are fetched, verified, and extracted.
The SDK directory is a minimal NDK package root, not a full Android Studio SDK.
EOF
      exit 0 ;;
    *) echo "error: unknown option: $1" >&2; exit 2 ;;
  esac
done

components=(go1.22.11 go1.26.4 ndk-r21e zig-0.13.0 clang-r383902b ondk-r29.3)
if [[ $only != all ]] && [[ ! " ${components[*]} " == *" $only "* ]]; then
  echo "error: unsupported bootstrap component: $only" >&2
  exit 2
fi
selected() { [[ $only == all || $only == "$1" ]]; }
sdk_dir=${sdk_dir:-"$cache/android-sdk"}
mkdir -p "$cache" "$cache/installed" "$sdk_dir/ndk"

fetch_verify() {
  local file=$1 url=$2 expected=$3 target="$cache/$1" tmp
  if [[ ! -f $target && $download -eq 1 ]]; then
    command -v curl >/dev/null || { echo "error: curl required for --download" >&2; return 3; }
    tmp="$target.part.$$"
    if ! curl --fail --location --retry 3 --output "$tmp" "$url"; then
      rm -f -- "$tmp"; return 3
    fi
    if ! echo "$expected  $tmp" | sha256sum --check --status; then
      echo "error: checksum mismatch for $file" >&2; rm -f -- "$tmp"; return 3
    fi
    if ! mv -- "$tmp" "$target"; then rm -f -- "$tmp"; return 3; fi
  fi
  if [[ ! -f $target ]]; then echo "MISSING $target (run with --download)" >&2; return 3; fi
  echo "$expected  $target" | sha256sum --check --status || {
    echo "INVALID checksum: $target" >&2; return 3;
  }
  echo "VERIFIED $file"
}

install_tar_gz() {
  local archive=$1 dest=$2 expected_version=$3 version_cmd=$4 version_arg=${5:-} strip_components=${6:-1} expected_tree=${7:-} tmp parent got tree
  if [[ -d $dest ]]; then
    if [[ -n $version_arg ]]; then got=$("$dest/$version_cmd" "$version_arg" 2>&1 | head -n 1 || true)
    else got=$("$dest/$version_cmd" 2>&1 | head -n 1 || true); fi
    [[ $got == "$expected_version" ]] || { echo "error: existing toolchain at $dest reports '$got', expected '$expected_version'" >&2; return 3; }
    if [[ -n $expected_tree ]]; then
      tree=$(python3 "$ROOT/scripts/hash-tree.py" "$dest")
      [[ $tree == "$expected_tree" ]] || { echo "error: existing toolchain tree at $dest has digest $tree, expected $expected_tree" >&2; return 3; }
    fi
    echo "INSTALLED $dest ($got)"
    return 0
  fi
  parent=$(dirname -- "$dest"); mkdir -p "$parent"
  tmp=$(mktemp -d "$parent/.guampy-toolchain.XXXXXXXX")
  if ! tar -xf "$archive" --strip-components="$strip_components" -C "$tmp"; then rm -rf -- "$tmp"; return 3; fi
  if [[ -n $version_arg ]]; then got=$("$tmp/$version_cmd" "$version_arg" 2>&1 | head -n 1 || true)
  else got=$("$tmp/$version_cmd" 2>&1 | head -n 1 || true); fi
  if [[ $got != "$expected_version" ]]; then
    echo "error: extracted archive at $archive reports '$got', expected '$expected_version'" >&2
    rm -rf -- "$tmp"; return 3
  fi
  if [[ -n $expected_tree ]]; then
    tree=$(python3 "$ROOT/scripts/hash-tree.py" "$tmp")
    if [[ $tree != "$expected_tree" ]]; then
      echo "error: extracted toolchain tree has digest $tree, expected $expected_tree" >&2
      rm -rf -- "$tmp"; return 3
    fi
  fi
  if ! mv -- "$tmp" "$dest"; then rm -rf -- "$tmp"; return 3; fi
  echo "INSTALLED $dest ($got)"
}

install_ndk_zip() {
  local archive=$1 dest=$2 tmp root
  if [[ -d $dest ]]; then
    grep -Fxq 'Pkg.Revision = 21.4.7075529' "$dest/source.properties" || {
      echo "error: existing NDK at $dest is not r21e" >&2; return 3;
    }
    echo "INSTALLED $dest (NDK r21e)"; return 0
  fi
  tmp=$(mktemp -d "$(dirname -- "$dest")/.guampy-ndk.XXXXXXXX")
  if ! unzip -q "$archive" -d "$tmp"; then rm -rf -- "$tmp"; return 3; fi
  root="$tmp/android-ndk-r21e"
  if [[ ! -f $root/source.properties ]] || ! grep -Fxq 'Pkg.Revision = 21.4.7075529' "$root/source.properties"; then
    echo "error: downloaded NDK archive does not identify as r21e" >&2; rm -rf -- "$tmp"; return 3
  fi
  if ! mv -- "$root" "$dest"; then rm -rf -- "$tmp"; return 3; fi
  rm -rf -- "$tmp"
  echo "INSTALLED $dest (NDK r21e)"
}

install_ondk() {
  local archive=$1 dest=$2 tmp root
  if [[ -d $dest ]]; then
    [[ $(<"$dest/ONDK_VERSION") == r29.3 ]] || { echo "error: existing Magisk ONDK at $dest is not r29.3" >&2; return 3; }
    echo "INSTALLED $dest (ONDK r29.3)"; return 0
  fi
  tmp=$(mktemp -d "$(dirname -- "$dest")/.guampy-ondk.XXXXXXXX")
  if ! tar -xJf "$archive" -C "$tmp"; then rm -rf -- "$tmp"; return 3; fi
  root="$tmp/ondk-r29.3"
  if [[ ! -f $root/ONDK_VERSION ]] || [[ $(<"$root/ONDK_VERSION") != r29.3 ]]; then
    echo "error: downloaded ONDK archive does not identify as r29.3" >&2; rm -rf -- "$tmp"; return 3
  fi
  if ! mv -- "$root" "$dest"; then rm -rf -- "$tmp"; return 3; fi
  rm -rf -- "$tmp"
  echo "INSTALLED $dest (ONDK r29.3)"
}

status=0
if selected go1.22.11; then
  if fetch_verify go1.22.11.linux-amd64.tar.gz https://go.dev/dl/go1.22.11.linux-amd64.tar.gz 0fc88d966d33896384fbde56e9a8d80a305dc17a9f48f1832e061724b1719991; then
    install_tar_gz "$cache/go1.22.11.linux-amd64.tar.gz" "$cache/installed/go-1.22.11" 'go version go1.22.11 linux/amd64' bin/go version || status=$?
  else status=$?; fi
fi
if selected go1.26.4; then
  if fetch_verify go1.26.4.linux-amd64.tar.gz https://go.dev/dl/go1.26.4.linux-amd64.tar.gz 1153d3d50e0ac764b447adfe05c2bcf08e889d42a02e0fe0259bd47f6733ad7f; then
    install_tar_gz "$cache/go1.26.4.linux-amd64.tar.gz" "$cache/installed/go-1.26.4" 'go version go1.26.4 linux/amd64' bin/go version || status=$?
  else status=$?; fi
fi
if selected ndk-r21e; then
  if fetch_verify android-ndk-r21e-linux-x86_64.zip https://dl.google.com/android/repository/android-ndk-r21e-linux-x86_64.zip ad7ce5467e18d40050dc51b8e7affc3e635c85bd8c59be62de32352328ed467e; then
    install_ndk_zip "$cache/android-ndk-r21e-linux-x86_64.zip" "$sdk_dir/ndk/21.4.7075529" || status=$?
  else status=$?; fi
fi
if selected zig-0.13.0; then
  if fetch_verify zig-linux-x86_64-0.13.0.tar.xz https://ziglang.org/download/0.13.0/zig-linux-x86_64-0.13.0.tar.xz d45312e61ebcc48032b77bc4cf7fd6915c11fa16e4aad116b66c9468211230ea; then
    install_tar_gz "$cache/zig-linux-x86_64-0.13.0.tar.xz" "$cache/installed/zig-0.13.0" 0.13.0 zig version || status=$?
  else status=$?; fi
fi
if selected clang-r383902b; then
  clang_archive="$cache/clang-r383902b.tar.gz"
  clang_url=https://android.googlesource.com/platform/prebuilts/clang/host/linux-x86/+archive/0e9e7035bf8ad42437c6156e5950eab13655b26c/clang-r383902b.tar.gz
  if [[ ! -f $clang_archive && $download -eq 1 ]]; then
    command -v curl >/dev/null || { echo "error: curl required for --download" >&2; status=3; }
    if [[ $status -eq 0 ]]; then
      clang_tmp="$clang_archive.part.$$"
      if curl --fail --location --retry 3 --output "$clang_tmp" "$clang_url"; then mv -- "$clang_tmp" "$clang_archive"; else rm -f -- "$clang_tmp"; status=3; fi
    fi
  fi
  if [[ ! -f $clang_archive ]]; then
    echo "MISSING $clang_archive (run with --download)" >&2; status=3
  elif install_tar_gz "$clang_archive" "$cache/installed/clang-r383902b" 'Android (6573524 based on r383902b) clang version 11.0.2 (https://android.googlesource.com/toolchain/llvm-project b397f81060ce6d701042b782172ed13bee898b79)' bin/clang --version 0 739e58dbc58cbec2ab4e13d80ea4ee2074e831c746fbcde94a2e520a87888e6d; then
    echo "VERIFIED clang-r383902b extracted-tree digest (Gitiles archive wrapper bytes are not stable)"
  else status=$?; fi
fi
if selected ondk-r29.3; then
  if fetch_verify ondk-r29.3-linux.tar.xz https://github.com/topjohnwu/ondk/releases/download/r29.3/ondk-r29.3-linux.tar.xz 4e1a1ea10d675593621ae755a3fcc79f9a839fff0b24ef74870844fd5a025e7f; then
    install_ondk "$cache/ondk-r29.3-linux.tar.xz" "$sdk_dir/ndk/magisk" || status=$?
  else status=$?; fi
fi

exit "$status"
