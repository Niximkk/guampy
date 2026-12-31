#!/usr/bin/env bash
set -euo pipefail

ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)

: "${GUAMP_KERNEL_SRC:?Set GUAMP_KERNEL_SRC to the pinned kernel source tree}"
: "${GUAMP_KERNEL_BUILD_DIR:?Set GUAMP_KERNEL_BUILD_DIR to the matching completed kernel output}"
: "${GUAMP_UNSIGNED_MODULE_DIR:?Set GUAMP_UNSIGNED_MODULE_DIR to the flat directory of final, unsigned .ko files}"
: "${GUAMP_SIGNED_MODULE_DIR:?Set GUAMP_SIGNED_MODULE_DIR to a new output directory}"
: "${GUAMP_LLVM_STRIP:?Set GUAMP_LLVM_STRIP to the pinned Android LLVM llvm-strip executable}"

release_file="$GUAMP_KERNEL_BUILD_DIR/include/config/kernel.release"
sign_file="$GUAMP_KERNEL_BUILD_DIR/scripts/sign-file"
key="$GUAMP_KERNEL_BUILD_DIR/certs/signing_key.pem"
cert="$GUAMP_KERNEL_BUILD_DIR/certs/signing_key.x509"
[[ -s $release_file && -x $sign_file && -s $key && -s $cert ]] || {
  echo "kernel output is missing its release, sign-file, or generated signing key" >&2
  exit 1
}
[[ -d $GUAMP_UNSIGNED_MODULE_DIR ]] || {
  echo "unsigned module directory does not exist: $GUAMP_UNSIGNED_MODULE_DIR" >&2
  exit 1
}
[[ ! -e $GUAMP_SIGNED_MODULE_DIR ]] || {
  echo "refusing to overwrite module output: $GUAMP_SIGNED_MODULE_DIR" >&2
  exit 1
}
[[ -x $GUAMP_LLVM_STRIP ]] || { echo "pinned llvm-strip is missing or not executable" >&2; exit 1; }
shopt -s nullglob
modules=("$GUAMP_UNSIGNED_MODULE_DIR"/*.ko)
(( ${#modules[@]} > 0 )) || { echo "no .ko files found" >&2; exit 1; }

release=$(<"$release_file")
mkdir -p "$GUAMP_SIGNED_MODULE_DIR"
for module in "${modules[@]}"; do
  if [[ -n $(modinfo -F signer "$module" 2>/dev/null || true) ]]; then
    echo "input module is already signed; refusing to append another signature: $module" >&2
    exit 1
  fi
  output="$GUAMP_SIGNED_MODULE_DIR/$(basename -- "$module")"
  install -m 0644 "$module" "$output"
  # Preserve the unsigned debug-rich build output. Strip only DWARF/debug
  # sections from the deployment copy, then sign the resulting bytes.
  "$GUAMP_LLVM_STRIP" --strip-debug "$output"
  "$sign_file" sha512 "$key" "$cert" "$output"
  [[ $(modinfo -F sig_hashalgo "$output") == sha512 ]] || {
    echo "unexpected signature hash for $output" >&2
    exit 1
  }
  [[ $(modinfo -F vermagic "$output" | awk '{print $1}') == "$release" ]] || {
    echo "module vermagic does not match kernel release: $output" >&2
    exit 1
  }
  python3 "$ROOT/scripts/verify-module-signature.py" \
    --certificate "$cert" "$output" >/dev/null
done

(
  cd "$GUAMP_SIGNED_MODULE_DIR"
  find . -maxdepth 1 -type f -name '*.ko' -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS
)
chmod 0644 "$GUAMP_SIGNED_MODULE_DIR/SHA256SUMS"
echo "Signed ${#modules[@]} modules with the matching private kernel build key."
echo "Keep the private key in the protected build directory; do not package it."
