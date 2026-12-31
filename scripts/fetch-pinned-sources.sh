#!/usr/bin/env bash
set -euo pipefail

: "${GUAMP_SOURCE_DIR:?Set GUAMP_SOURCE_DIR to a new directory for pinned source checkouts}"
[[ ! -e $GUAMP_SOURCE_DIR ]] || {
  echo "refusing to reuse source directory: $GUAMP_SOURCE_DIR" >&2
  exit 1
}
mkdir -p "$GUAMP_SOURCE_DIR"
SOURCE_ROOT="$GUAMP_SOURCE_DIR/sources"
ANDROID_TOP="$GUAMP_SOURCE_DIR/android-tree"
mkdir -p "$SOURCE_ROOT" "$ANDROID_TOP/motorola/kernel" \
  "$ANDROID_TOP/vendor/qcom/opensource/wlan" "$ANDROID_TOP/kernel"

fetch() {
  local name=$1 url=$2 revision=$3 path="$SOURCE_ROOT/$1"
  echo "Fetching $name at $revision"
  git clone --filter=blob:none --no-checkout "$url" "$path"
  git -C "$path" checkout --detach "$revision"
  local actual
  actual=$(git -C "$path" rev-parse HEAD)
  [[ $actual == "$revision" ]] || {
    echo "$name checkout mismatch: expected $revision, got $actual" >&2
    exit 1
  }
  if [[ $name == magisk ]]; then
    git -C "$path" submodule update --init --recursive
  fi
}

# Independent source roots recovered from the original Android/vendor tree.
# No aggregate repo manifest was preserved, so do not invent one.
fetch kernel https://github.com/MotorolaMobilityLLC/kernel-msm.git e033be89f350fffc8e3d8fe1f18030c97cbf46a0
fetch techpack-camera https://github.com/MotorolaMobilityLLC/kernel-msm-techpack-camera.git 1a102bb84d559881cbb182ee2aed4ac1267ba8b0
fetch techpack-display https://github.com/MotorolaMobilityLLC/kernel-msm-techpack-display.git 546e69c54aeaf1306ab5c307084d6b345b648c87
fetch techpack-video https://github.com/MotorolaMobilityLLC/kernel-msm-techpack-video.git 45075fe28891953b493eeea4eacc6200bb6ff026
fetch moby https://github.com/moby/moby.git 4c9b3b011ae4c30145a7b344c870bdda01b454e2
fetch docker-cli https://github.com/docker/cli.git 9f9e4058019a37304dc6572ffcbb409d529b59d8
fetch docker-compose https://github.com/docker/compose.git ef1931c8de74c96a01f5b9541f893ba6ed0d7a19
fetch containerd https://github.com/containerd/containerd.git bcc810d6b9066471b0b6fa75f557a15a1cbf31bb
fetch runc https://github.com/opencontainers/runc.git 6c52b3fc541fb26fe8c374d5f58112a0a5dbda66
fetch magisk https://github.com/topjohnwu/Magisk.git ccb264f33aa245aba26a9b2508a54c40041eb46e
fetch libseccomp https://github.com/seccomp/libseccomp.git 292a4aa70d70908b75a29568727576680fbdf5f5
fetch motorola-modules https://github.com/MotorolaMobilityLLC/motorola-kernel-modules.git ae8541f625f0bde0293c7130366f4f805954a4e0
fetch qca-wlan https://github.com/MotorolaMobilityLLC/vendor-qcom-opensource-wlan-qcacld-3.0.git 582d820cb1eff19e80ff14601b07bdb7682b1d27
fetch qca-fw-api https://github.com/MotorolaMobilityLLC/vendor-qcom-opensource-wlan-fw-api.git b1609c6815b485f74c96666c0d29113e556f9c77
fetch qca-wifi-host-cmn https://github.com/MotorolaMobilityLLC/vendor-qcom-opensource-wlan-qca-wifi-host-cmn.git 20defe18a320d528b1c3dfe820e2526be80cde0a
fetch qcom-audio-kernel https://github.com/MotorolaMobilityLLC/vendor-qcom-opensource-audio-kernel.git c4745e4e63c744de5f75aa258cb580cb651af8c1

ln -s ../../../sources/motorola-modules "$ANDROID_TOP/motorola/kernel/modules"
ln -s ../../sources/kernel "$ANDROID_TOP/kernel/msm-4.19"
ln -s ../../../../../sources/qca-wlan "$ANDROID_TOP/vendor/qcom/opensource/wlan/qcacld-3.0"
ln -s ../../../../../sources/qca-fw-api "$ANDROID_TOP/vendor/qcom/opensource/wlan/fw-api"
ln -s ../../../../../sources/qca-wifi-host-cmn "$ANDROID_TOP/vendor/qcom/opensource/wlan/qca-wifi-host-cmn"
ln -s ../../../../sources/qcom-audio-kernel "$ANDROID_TOP/vendor/qcom/opensource/audio-kernel"

echo "Pinned source checkouts ready at $GUAMP_SOURCE_DIR"
echo "Runtime and kernel: $SOURCE_ROOT; module scripts Android top: $ANDROID_TOP"
echo "Patches are separate inputs; apply them only in these new disposable trees."
