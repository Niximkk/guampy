#!/usr/bin/env bash

set -eo pipefail

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
source "$SCRIPT_DIR/kernel-build-env.sh"

SRC="$GUAMP_KERNEL_SRC"
OUT="$GUAMP_KERNEL_BUILD_DIR"
TOP="$GUAMP_ANDROID_TOP"
MOTO="$TOP/motorola/kernel/modules"

STAGE="${GUAMP_MODULE_STAGE:-$OUT/vendor-modules-unsigned}"
SYMVERS="$OUT/vendor-symvers"
LOGS="$OUT/build-logs"

mkdir -p "$STAGE" "$SYMVERS" "$LOGS"

EXTRA_SYMBOLS=()
COUNT=0

build_module() {
    local dir="$1"
    local name="$2"
    shift 2

    local path="$MOTO/$dir"
    local log="$LOGS/${name%.ko}.log"

    COUNT=$((COUNT + 1))

    echo
    echo "===== [$COUNT/21] $name ====="

    make -j"${GUAMP_BUILD_JOBS:-8}" \
        -C "$SRC" \
        O="$OUT" \
        M="$path" \
        "${KBUILD_ARGS[@]}" \
        TOP="$TOP" \
        ANDROID_BUILD_TOP="$TOP" \
        MODULE_KERNEL_VERSION=4.19 \
        KBUILD_EXTRA_SYMBOLS="${EXTRA_SYMBOLS[*]}" \
        "$@" \
        modules > "$log" 2>&1 || {
            tail -n 80 "$log"
            echo "BUILD FAILED: $name"
            exit 1
        }

    test -s "$path/$name"
    test -f "$path/Module.symvers"

    cp "$path/$name" "$STAGE/$name"

    cp "$path/Module.symvers" \
        "$SYMVERS/${name%.ko}.symvers"

    EXTRA_SYMBOLS+=(
        "$SYMVERS/${name%.ko}.symvers"
    )

    echo "BUILD OK: $name"
}

build_module drivers/sensors sensors_class.ko

build_module drivers/misc/abov_mmi_overlay abov_sar_mmi_overlay.ko

build_module drivers/mmi_annotate mmi_annotate.ko

build_module drivers/mmi_info mmi_info.ko

build_module drivers/tzlog_dump tzlog_dump.ko

build_module drivers/watchdog_cpu_ctx watchdog_cpu_ctx.ko

build_module drivers/watchdogtest watchdogtest.ko

build_module drivers/misc/utag utags.ko

build_module drivers/input/misc/qpnp_power_on_mmi qpnp-power-on-mmi.ko

build_module drivers/power/qpnp_adaptive_charge qpnp_adaptive_charge.ko

build_module drivers/misc/mmi_sys_temp mmi_sys_temp.ko

build_module drivers/moto_f_usbnet moto_f_usbnet.ko

build_module drivers/media/platform/msm/camera/cam_sensor_module/cam_cci cci_intf.ko

build_module fs/exfat exfat.ko

build_module drivers/input/misc/goodix_fod_mmi goodix_fod_mmi.ko

build_module drivers/input/misc/fpc_fps_mmi fpc1020_mmi.ko

build_module drivers/input/touchscreen/chipone_tddi_mmi chipone_tddi_mmi.ko

build_module drivers/input/touchscreen/himax_v3_mmi himax_v3_mmi.ko \
    CONFIG_INPUT_TOUCHSCREEN_HIMAX_V2_MMI_0FLASH=y \
    CONFIG_INPUT_HIMAX_V2_MMI_IC_NAME_D=hx83102d

build_module drivers/input/touchscreen/himax_v3_mmi/support_ic/himax_v3_mmi_hx83102d himax_v3_mmi_hx83102d.ko \
    CONFIG_INPUT_HIMAX_V2_MMI_IC_NAME_D=hx83102d

build_module drivers/input/touchscreen/ili9882_mmi ili9882_mmi.ko

build_module drivers/input/touchscreen/nova_0flash_mmi nova_0flash_mmi.ko

echo
echo "===== MOTOROLA BUILD COMPLETE ====="
echo "Compiled: $COUNT/21"

find "$STAGE" -maxdepth 1 -name '*.ko' | sort
