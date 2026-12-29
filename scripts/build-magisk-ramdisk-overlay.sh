#!/usr/bin/env bash
set -euo pipefail

# Assemble the recovered Magisk overlay.d payload locally; never install/flash.
: "${GUAMP_MAGISKBOOT:?Set GUAMP_MAGISKBOOT to Magisk v30.6 magiskboot}"
: "${GUAMP_BASE_BOOT:?Set GUAMP_BASE_BOOT to a reviewed Magisk-patched base boot image}"
: "${GUAMP_SIGNED_MODULE_DIR:?Set GUAMP_SIGNED_MODULE_DIR to final signed .ko files}"
: "${GUAMP_VINTF_MATRIX:?Set GUAMP_VINTF_MATRIX to firmware-matched compatibility_matrix.4.xml}"
: "${GUAMP_RAMDISK_OUT:?Set GUAMP_RAMDISK_OUT to a new ramdisk.cpio output path}"

for input in "$GUAMP_MAGISKBOOT" "$GUAMP_BASE_BOOT" "$GUAMP_VINTF_MATRIX"; do
  [[ -s $input ]] || { echo "missing or empty input: $input" >&2; exit 1; }
done
[[ -d $GUAMP_SIGNED_MODULE_DIR ]] || { echo "signed module directory is missing" >&2; exit 1; }
[[ ! -e $GUAMP_RAMDISK_OUT && ! -e "$GUAMP_RAMDISK_OUT.manifest" ]] || {
  echo "refusing to overwrite ramdisk or its manifest" >&2; exit 1;
}
shopt -s nullglob
modules=("$GUAMP_SIGNED_MODULE_DIR"/*.ko)
(( ${#modules[@]} > 0 )) || { echo "no signed .ko files found" >&2; exit 1; }
for module in "${modules[@]}"; do
  [[ -n $(modinfo -F signer "$module" 2>/dev/null || true) ]] || {
    echo "module has no signature: $module" >&2; exit 1;
  }
  [[ $(modinfo -F sig_hashalgo "$module") == sha512 ]] || {
    echo "module does not use sha512 signatures: $module" >&2; exit 1;
  }
done

work=$(mktemp -d "${TMPDIR:-/tmp}/guamp-overlay.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work/input" "$work/extracted"
(
  cd "$work"
  "$GUAMP_MAGISKBOOT" unpack "$GUAMP_BASE_BOOT" >unpack.log 2>&1
  set +e
  "$GUAMP_MAGISKBOOT" cpio ramdisk.cpio test
  status=$?
  set -e
  [[ $status -eq 1 ]] || { echo "base boot ramdisk must be Magisk-patched (status $status)" >&2; exit 1; }
)

cp "$GUAMP_VINTF_MATRIX" "$work/input/compatibility_matrix.4.xml"
for module in "${modules[@]}"; do
  name=$(basename -- "$module")
  [[ $name != *[!A-Za-z0-9_.+-]* ]] || { echo "unsafe module filename: $name" >&2; exit 1; }
  cp "$module" "$work/input/$name"
done

exists() {
  local entry=$1 status
  set +e
  (cd "$work" && "$GUAMP_MAGISKBOOT" cpio ramdisk.cpio "exists $entry" >/dev/null 2>&1)
  status=$?
  set -e
  case $status in 0) return 0 ;; 1) return 1 ;; *) echo "magiskboot cpio exists failed: $entry" >&2; exit 1 ;; esac
}
ensure_dir() {
  local entry=$1
  if ! exists "$entry"; then
    (cd "$work" && "$GUAMP_MAGISKBOOT" cpio ramdisk.cpio "mkdir 0755 $entry")
  fi
}
if exists overlay.d/vendor/lib/modules; then
  module_listing=$(cd "$work" && "$GUAMP_MAGISKBOOT" cpio ramdisk.cpio 'ls overlay.d/vendor/lib/modules')
  while IFS= read -r line; do
    entry=${line##* }
    [[ $entry == overlay.d/vendor/lib/modules/*.ko ]] || continue
    (cd "$work" && "$GUAMP_MAGISKBOOT" cpio ramdisk.cpio "rm $entry")
  done <<< "$module_listing"
fi
if exists overlay.d/system/etc/vintf/compatibility_matrix.4.xml; then
  (cd "$work" && "$GUAMP_MAGISKBOOT" cpio ramdisk.cpio 'rm overlay.d/system/etc/vintf/compatibility_matrix.4.xml')
fi
for entry in overlay.d overlay.d/vendor overlay.d/vendor/lib overlay.d/vendor/lib/modules overlay.d/system overlay.d/system/etc overlay.d/system/etc/vintf; do
  ensure_dir "$entry"
done

cpio="$work/ramdisk.cpio"
for module in "${modules[@]}"; do
  name=$(basename -- "$module")
  (cd "$work/input" && "$GUAMP_MAGISKBOOT" cpio "$cpio" "add 0644 overlay.d/vendor/lib/modules/$name $name")
  (cd "$work" && "$GUAMP_MAGISKBOOT" cpio ramdisk.cpio "extract overlay.d/vendor/lib/modules/$name extracted/$name")
  cmp -s "$work/input/$name" "$work/extracted/$name" || { echo "module extraction mismatch: $name" >&2; exit 1; }
done
(cd "$work/input" && "$GUAMP_MAGISKBOOT" cpio "$cpio" 'add 0644 overlay.d/system/etc/vintf/compatibility_matrix.4.xml compatibility_matrix.4.xml')
(cd "$work" && "$GUAMP_MAGISKBOOT" cpio ramdisk.cpio 'extract overlay.d/system/etc/vintf/compatibility_matrix.4.xml extracted/compatibility_matrix.4.xml')
cmp -s "$GUAMP_VINTF_MATRIX" "$work/extracted/compatibility_matrix.4.xml" || { echo "VINTF matrix extraction mismatch" >&2; exit 1; }

mkdir -p "$(dirname -- "$GUAMP_RAMDISK_OUT")"
install -m 0644 "$cpio" "$GUAMP_RAMDISK_OUT"
{
  printf 'sha256  filename\n'
  sha256sum "$GUAMP_RAMDISK_OUT" | awk '{print $1, "ramdisk.cpio"}'
  for module in "${modules[@]}"; do
    name=$(basename -- "$module")
    sha256sum "$module" | awk -v name="$name" '{print $1, name}'
  done
  sha256sum "$GUAMP_VINTF_MATRIX" | awk '{print $1, "compatibility_matrix.4.xml"}'
} >"$GUAMP_RAMDISK_OUT.manifest"
chmod 0644 "$GUAMP_RAMDISK_OUT.manifest"
echo "Created and verified Magisk ramdisk overlay with ${#modules[@]} signed modules."
echo "No device was accessed. Keep firmware, module keys, and credentials private."
