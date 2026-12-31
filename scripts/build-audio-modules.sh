#!/usr/bin/env bash

set -eo pipefail

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)
source "$SCRIPT_DIR/kernel-build-env.sh"

SRC="$GUAMP_KERNEL_SRC"
OUT="$GUAMP_KERNEL_BUILD_DIR"
TOP="$GUAMP_ANDROID_TOP"
AUDIO="$TOP/vendor/qcom/opensource/audio-kernel"

STAGE="${GUAMP_MODULE_STAGE:-$OUT/vendor-modules-unsigned}"
SYMVERS="$OUT/vendor-symvers"
LOGS="$OUT/build-logs"

mkdir -p "$STAGE" "$SYMVERS" "$LOGS"

if [ -e "$AUDIO/Kbuild" ]; then
    echo "ERROR: Kbuild already exists"
    exit 1
fi

LINKS=(soc/core.h include/soc/internal.h soc/pinctrl-utils.h)
ORIGINAL_LINKS=()
TARGETS=(
    "$SRC/drivers/pinctrl/core.h"
    "$SRC/drivers/base/regmap/internal.h"
    "$SRC/drivers/pinctrl/pinctrl-utils.h"
)
for link in "${LINKS[@]}"; do
    if [[ ! -L "$AUDIO/$link" ]]; then
        echo "expected upstream kernel-header symlink is missing: $AUDIO/$link" >&2
        exit 1
    fi
    ORIGINAL_LINKS+=("$(readlink -- "$AUDIO/$link")")
done

restore_audio_inputs() {
    rm -f "$AUDIO/Kbuild"
    for i in "${!LINKS[@]}"; do
        rm -f -- "$AUDIO/${LINKS[$i]}"
        ln -s -- "${ORIGINAL_LINKS[$i]}" "$AUDIO/${LINKS[$i]}"
    done
}
trap restore_audio_inputs EXIT

for i in "${!LINKS[@]}"; do
    [[ -s ${TARGETS[$i]} ]] || {
        echo "required kernel-internal header is missing: ${TARGETS[$i]}" >&2
        exit 1
    }
    ln -sfn -- "${TARGETS[$i]}" "$AUDIO/${LINKS[$i]}"
done

cat > "$AUDIO/Kbuild" <<'KBUILD'
obj-m += ipc/
obj-m += dsp/
obj-m += dsp/codecs/
obj-m += soc/
obj-m += asoc/
obj-m += asoc/codecs/
obj-m += asoc/codecs/bolero/
obj-m += asoc/codecs/wcd937x/
obj-m += asoc/codecs/rouleur/
KBUILD

echo "===== BUILDING QUALCOMM AUDIO ====="

make -j"${GUAMP_BUILD_JOBS:-8}" \
    -C "$SRC" \
    O="$OUT" \
    M="$AUDIO" \
    "${KBUILD_ARGS[@]}" \
    TOP="$TOP" \
    ANDROID_BUILD_TOP="$TOP" \
    AUDIO_ROOT="$AUDIO" \
    BOARD_PLATFORM=bengal \
    CONFIG_SND_SOC_BENGAL=m \
    TARGET_BUILD_VARIANT=user \
    MODNAME=audio \
    KBUILD_EXTRA_SYMBOLS="" \
    modules 2>&1 | tee "$LOGS/audio.log"

cp "$AUDIO/Module.symvers" \
    "$SYMVERS/audio.symvers"

COUNT=0

stage() {
    test -s "$AUDIO/$1"
    cp "$AUDIO/$1" "$STAGE/$2"
    COUNT=$((COUNT + 1))
    echo "[$COUNT/29] $2"
}

stage ipc/apr_dlkm.ko audio_apr.ko
stage dsp/q6_dlkm.ko audio_q6.ko
stage dsp/adsp_loader_dlkm.ko audio_adsp_loader.ko
stage dsp/q6_notifier_dlkm.ko audio_q6_notifier.ko
stage dsp/usf_dlkm.ko audio_usf.ko
stage dsp/q6_pdr_dlkm.ko audio_q6_pdr.ko
stage dsp/codecs/native_dlkm.ko audio_native.ko
stage soc/pinctrl_lpi_dlkm.ko audio_pinctrl_lpi.ko
stage soc/swr_dlkm.ko audio_swr.ko
stage soc/swr_ctrl_dlkm.ko audio_swr_ctrl.ko
stage soc/snd_event_dlkm.ko audio_snd_event.ko
stage asoc/platform_dlkm.ko audio_platform.ko
stage asoc/machine_dlkm.ko audio_machine_bengal.ko
stage asoc/codecs/wcd_core_dlkm.ko audio_wcd_core.ko
stage asoc/codecs/wcd9xxx_dlkm.ko audio_wcd9xxx.ko
stage asoc/codecs/wsa881x_analog_dlkm.ko audio_wsa881x_analog.ko
stage asoc/codecs/mbhc_dlkm.ko audio_mbhc.ko
stage asoc/codecs/stub_dlkm.ko audio_stub.ko
stage asoc/codecs/aw882xx_dlkm.ko audio_snd_soc_aw882xx.ko
stage asoc/codecs/fs16xx_dlkm.ko audio_snd_soc_fs16xx.ko
stage asoc/codecs/bolero/bolero_cdc_dlkm.ko audio_bolero_cdc.ko
stage asoc/codecs/bolero/va_macro_dlkm.ko audio_va_macro.ko
stage asoc/codecs/bolero/tx_macro_dlkm.ko audio_tx_macro.ko
stage asoc/codecs/bolero/rx_macro_dlkm.ko audio_rx_macro.ko
stage asoc/codecs/wcd937x/wcd937x_dlkm.ko audio_wcd937x.ko
stage asoc/codecs/wcd937x/wcd937x_slave_dlkm.ko audio_wcd937x_slave.ko
stage asoc/codecs/rouleur/rouleur_dlkm.ko audio_rouleur.ko
stage asoc/codecs/rouleur/rouleur_slave_dlkm.ko audio_rouleur_slave.ko
stage asoc/codecs/rouleur/pm2250_spmi_dlkm.ko audio_pm2250_spmi.ko

echo "===== AUDIO BUILD COMPLETE ====="
echo "Compiled: $COUNT/29"

test "$COUNT" -eq 29

echo "===== TOTAL STAGED MODULES ====="
find "$STAGE" -maxdepth 1 -name '*.ko' | wc -l
