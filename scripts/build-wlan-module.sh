#!/usr/bin/env bash

set -eo pipefail

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
source "$SCRIPT_DIR/kernel-build-env.sh"
if [[ -n ${GUAMP_BUILD_TOOLS_BIN:-} ]]; then
    export PATH="$GUAMP_BUILD_TOOLS_BIN:$PATH"
fi

# The pinned Qualcomm Kbuild invokes `python` (not `python3`) when resolving
# Android-tree paths. Keep this compatibility shim private and temporary on
# hosts that only provide python3.
python_shim_dir=""
if ! command -v python >/dev/null 2>&1; then
    python3_path=$(command -v python3) || {
        echo "Qualcomm WLAN Kbuild requires python3" >&2
        exit 1
    }
    python_shim_dir=$(mktemp -d "${TMPDIR:-/tmp}/guamp-python.XXXXXXXX")
    ln -s -- "$python3_path" "$python_shim_dir/python"
    export PATH="$python_shim_dir:$PATH"
fi

# qcacld's composite wlan.o link recipe exceeds the per-string exec limit when
# source checkouts have long absolute paths. Keep its Android top alias short.
short_top_dir=$(mktemp -d "/tmp/g.XXXXXXXX")
TOP="$short_top_dir/top"
cleanup_wlan_build_inputs() {
    if [[ -n $python_shim_dir ]]; then
        rm -f -- "$python_shim_dir/python"
        rmdir -- "$python_shim_dir"
    fi
    rm -f -- "$TOP"
    rmdir -- "$short_top_dir"
}
trap cleanup_wlan_build_inputs EXIT
ln -s -- "$GUAMP_ANDROID_TOP" "$TOP"

SRC="$GUAMP_KERNEL_SRC"
OUT="$GUAMP_KERNEL_BUILD_DIR"
WLAN="$TOP/vendor/qcom/opensource/wlan/qcacld-3.0"

STAGE="${GUAMP_MODULE_STAGE:-$OUT/vendor-modules-unsigned}"
SYMVERS="$OUT/vendor-symvers"
LOGS="$OUT/build-logs"

mkdir -p "$STAGE" "$SYMVERS" "$LOGS"

echo "===== BUILDING QUALCOMM WLAN ====="

# The recovered qcacld Kbuild links a large composite object in one command.
# On common 8 MiB stack defaults that command exceeds execve's 2 MiB argument
# limit; a larger per-process stack raises ARG_MAX for this build shell.
ulimit -s 65536 || {
    echo "cannot raise the build shell stack limit for qcacld's large link command" >&2
    exit 1
}

make -j"${GUAMP_BUILD_JOBS:-8}" \
    -C "$SRC" \
    O="$OUT" \
    M="$WLAN" \
    "${KBUILD_ARGS[@]}" \
    ANDROID_BUILD_TOP="$TOP" \
    TOP="$TOP" \
    WLAN_ROOT=vendor/qcom/opensource/wlan/qcacld-3.0 \
    WLAN_COMMON_ROOT=../qca-wifi-host-cmn \
    WLAN_COMMON_INC=vendor/qcom/opensource/wlan/qca-wifi-host-cmn \
    WLAN_FW_API=vendor/qcom/opensource/wlan/fw-api \
    WLAN_PROFILE=default \
    DYNAMIC_SINGLE_CHIP= \
    MODNAME=wlan \
    BOARD_PLATFORM=bengal \
    CONFIG_QCA_CLD_WLAN=m \
    KBUILD_EXTRA_SYMBOLS="" \
    modules 2>&1 | tee "$LOGS/wlan.log"

test -s "$WLAN/wlan.ko"
test -f "$WLAN/Module.symvers"

cp "$WLAN/wlan.ko" "$STAGE/qca_cld3_wlan.ko"
cp "$WLAN/Module.symvers" "$SYMVERS/wlan.symvers"

echo "===== WLAN BUILD COMPLETE ====="

modinfo "$STAGE/qca_cld3_wlan.ko" |
    grep -E '^(name|vermagic|license|depends):'

echo "===== TOTAL STAGED MODULES ====="
find "$STAGE" -maxdepth 1 -name '*.ko' | wc -l
