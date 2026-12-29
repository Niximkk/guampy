#!/usr/bin/env bash
set -euo pipefail

ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
: "${GUAMP_MOBY_SRC:?Set GUAMP_MOBY_SRC to the pinned, patched Moby tree}"
: "${GUAMP_CONTAINERD_SRC:?Set GUAMP_CONTAINERD_SRC to the pinned, patched containerd tree}"
: "${GUAMP_RUNC_SRC:?Set GUAMP_RUNC_SRC to the pinned, patched runc tree}"
: "${GUAMP_LIBSECCOMP_PREFIX:?Set GUAMP_LIBSECCOMP_PREFIX to the ARM64 static libseccomp prefix}"
: "${GUAMP_RUNC_CC:?Set GUAMP_RUNC_CC to the ARM64 cross C compiler used for runc}"
: "${GUAMP_RUNTIME_GO:?Set GUAMP_RUNTIME_GO to the Go 1.22.11 Guampy toolchain built from toolchains/go}"
: "${GUAMP_RUNC_GO:?Set GUAMP_RUNC_GO to the stock Go 1.22.11 toolchain for runc}"
: "${GUAMP_RUNTIME_OUT:?Set GUAMP_RUNTIME_OUT to a new output directory}"
BUILD_TIME=${GUAMP_BUILD_TIME:-2026-12-27T03:57:45Z}

[[ ! -e $GUAMP_RUNTIME_OUT ]] || { echo "output path already exists: $GUAMP_RUNTIME_OUT" >&2; exit 1; }
version=$("$GUAMP_RUNTIME_GO" version)
case "$version" in
  'go version go1.22.11 '*) ;;
  *) echo "runtime components require the observed Go 1.22.11 toolchain; got: $version" >&2; exit 1 ;;
esac
case "$("$GUAMP_RUNC_GO" version)" in
  'go version go1.22.11 '*) ;;
  *) echo "runc requires the observed Go 1.22.11 toolchain; got: $("$GUAMP_RUNC_GO" version)" >&2; exit 1 ;;
esac
[[ -r "$(dirname -- "$(dirname -- "$(readlink -f -- "$GUAMP_RUNTIME_GO")")")/src/net/dnsclient_unix.go" ]] || {
  echo "cannot locate the Go source tree for GUAMP_RUNTIME_GO" >&2
  exit 1
}
go_root=$(dirname -- "$(dirname -- "$(readlink -f -- "$GUAMP_RUNTIME_GO")")")
grep -Fq 'resolvConf.tryUpdate("/data/adb/homeserver/config/resolv.conf")' \
  "$go_root/src/net/dnsclient_unix.go" || {
  echo "runtime Go toolchain is missing the Guampy Android resolver patch" >&2
  exit 1
}

check_tree() {
  local name=$1 path=$2 revision=$3 patch=$4 actual
  actual=$(git -C "$path" rev-parse HEAD)
  [[ $actual == "$revision" ]] || {
    echo "$name revision mismatch: expected $revision, got $actual" >&2
    exit 1
  }
  git -C "$path" apply --reverse --check "$ROOT/$patch" || {
    echo "$name does not contain the recorded GUAMP patch: $patch" >&2
    exit 1
  }
}

check_tree moby "$GUAMP_MOBY_SRC" 4c9b3b011ae4c30145a7b344c870bdda01b454e2 runtime/docker/patches/0001-android-runtime-compat.patch
check_tree containerd "$GUAMP_CONTAINERD_SRC" bcc810d6b9066471b0b6fa75f557a15a1cbf31bb runtime/containerd/patches/0001-android-runtime-compat.patch
check_tree runc "$GUAMP_RUNC_SRC" 6c52b3fc541fb26fe8c374d5f58112a0a5dbda66 runtime/runc/patches/0001-android-runtime-compat.patch

mkdir -p "$GUAMP_RUNTIME_OUT/moby" "$GUAMP_RUNTIME_OUT/containerd" "$GUAMP_RUNTIME_OUT/runc"

# The pinned Moby tree has vendor.mod but no go.mod. The historical build
# created this minimal module declaration temporarily; keep that behavior and
# refuse to overwrite a file supplied by the operator.
[[ ! -e $GUAMP_MOBY_SRC/go.mod ]] || {
  echo "refusing to replace existing Moby go.mod" >&2
  exit 1
}
cleanup_moby_mod() { rm -f "$GUAMP_MOBY_SRC/go.mod"; }
trap cleanup_moby_mod EXIT
cat > "$GUAMP_MOBY_SRC/go.mod" <<'EOF'
module github.com/docker/docker

go 1.22.0
EOF

MOBY_TAGS='netgo osusergo static_build exclude_graphdriver_btrfs exclude_graphdriver_devicemapper exclude_graphdriver_zfs'
MOBY_LDFLAGS="-s -w -X github.com/docker/docker/dockerversion.Version=27.5.1-guamp.3 -X github.com/docker/docker/dockerversion.GitCommit=4c9b3b0-guamp.3 -X github.com/docker/docker/dockerversion.BuildTime=$BUILD_TIME"
(
  cd "$GUAMP_MOBY_SRC"
  GO111MODULE=on GOTOOLCHAIN=local CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
    "$GUAMP_RUNTIME_GO" build -mod=vendor -modfile=vendor.mod -trimpath -tags "$MOBY_TAGS" \
    -ldflags "$MOBY_LDFLAGS" -o "$GUAMP_RUNTIME_OUT/moby/dockerd" ./cmd/dockerd
)

cleanup_moby_mod
trap - EXIT

# The installed containerd binaries embed this version and source revision.
# These values were recovered from the installed ELF strings and Go build
# metadata; the complete original shell command was not retained.
CONTAINERD_LDFLAGS="-s -w -X github.com/containerd/containerd/version.Version=1.7.25-guamp.2 -X github.com/containerd/containerd/version.Revision=bcc810d6b9066471b0b6fa75f557a15a1cbf31bb -X github.com/containerd/containerd/version.Package=github.com/containerd/containerd"
(
  cd "$GUAMP_CONTAINERD_SRC"
  CGO_ENABLED=0 GOOS=linux GOARCH=arm64 GOTOOLCHAIN=local \
    "$GUAMP_RUNTIME_GO" build -mod=vendor -trimpath -tags 'no_btrfs no_devmapper' \
    -ldflags="$CONTAINERD_LDFLAGS" -o "$GUAMP_RUNTIME_OUT/containerd/containerd" ./cmd/containerd
  CGO_ENABLED=0 GOOS=linux GOARCH=arm64 GOTOOLCHAIN=local \
    "$GUAMP_RUNTIME_GO" build -mod=vendor -trimpath -tags 'no_btrfs no_devmapper' \
    -ldflags="$CONTAINERD_LDFLAGS -extldflags '-static'" \
    -o "$GUAMP_RUNTIME_OUT/containerd/containerd-shim-runc-v2" ./cmd/containerd-shim-runc-v2
)

# This follows the recorded private runc build environment: seccomp enabled,
# static ARM64 libseccomp, external static link, and the Android-compatible
# cross compiler supplied explicitly by the operator.
(
  cd "$GUAMP_RUNC_SRC"
  export CGO_ENABLED=1 GOOS=linux GOARCH=arm64 GOTOOLCHAIN=local
  export CC="$GUAMP_RUNC_CC"
  export PKG_CONFIG_LIBDIR="$GUAMP_LIBSECCOMP_PREFIX/lib/pkgconfig"
  export PKG_CONFIG_PATH=
  export CGO_CFLAGS=-O2 CGO_LDFLAGS=-static
  "$GUAMP_RUNC_GO" build -mod=vendor -trimpath -tags 'seccomp netgo osusergo' \
    -ldflags="-s -w -linkmode external -extldflags '-static'" \
    -o "$GUAMP_RUNTIME_OUT/runc/runc-guamp" .
)

# The Go standard library itself must be built against the Guampy resolver
# path. Check each result so accidentally using stock Go cannot silently
# produce binaries that read Android's inaccessible /etc/resolv.conf.
for binary in "$GUAMP_RUNTIME_OUT/moby/dockerd" \
              "$GUAMP_RUNTIME_OUT/containerd/containerd" \
              "$GUAMP_RUNTIME_OUT/containerd/containerd-shim-runc-v2"; do
  grep -aFq '/data/adb/homeserver/config/resolv.conf' "$binary" || {
    echo "built binary lacks Guampy resolver path: $binary" >&2
    exit 1
  }
done

(
  cd "$GUAMP_RUNTIME_OUT"
  find . -type f ! -name SHA256SUMS -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS
)
echo "Built runtime components locally at: $GUAMP_RUNTIME_OUT"
echo "No device transfer or installation was performed."
