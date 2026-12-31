#!/usr/bin/env bash
set -euo pipefail

ROOT=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)
OUT=${GUAMP_DROPBEAR_SOURCE_DIR:-"$ROOT/networking/guamp-netd/deploy/ssh/source"}
BASE=https://matt.ucc.asn.au/dropbear/releases
ARCHIVE=dropbear-2026.95.tar.bz2
EXPECTED_SHA=931b8ed5e8f5493951af656bf0e52164e7cc49a073f8942fabb580472680ad36
EXPECTED_FPR=F7347EF2EE2E07A267628CA944931494F29C6773

if [[ -e $OUT ]]; then
  for file in "$ARCHIVE" "$ARCHIVE.asc" SHA256SUM.asc dropbear-key-2015.asc; do
    [[ -s $OUT/$file ]] || { echo "existing source directory is incomplete: missing $file" >&2; exit 3; }
  done
  printf '%s  %s\n' "$EXPECTED_SHA" "$OUT/$ARCHIVE" | sha256sum --check --status || {
    echo "existing Dropbear archive checksum mismatch" >&2; exit 3;
  }
  echo "Verified existing Dropbear source inputs in $OUT"
  exit 0
fi

mkdir -m 0700 -p "$OUT"
temporary=$(mktemp -d "${TMPDIR:-/tmp}/guampy-dropbear-fetch.XXXXXXXX")
gnupg=$(mktemp -d "${TMPDIR:-/tmp}/guampy-dropbear-gnupg.XXXXXXXX")
chmod 0700 "$gnupg"
cleanup() { rm -rf -- "$temporary" "$gnupg"; }
trap cleanup EXIT

for file in "$ARCHIVE" "$ARCHIVE.asc" SHA256SUM.asc dropbear-key-2015.asc; do
  curl --fail --location --retry 3 --silent --show-error "$BASE/$file" -o "$temporary/$file"
done
printf '%s  %s\n' "$EXPECTED_SHA" "$temporary/$ARCHIVE" | sha256sum --check --status || {
  echo "downloaded Dropbear archive checksum mismatch" >&2; exit 3;
}
gpg --homedir "$gnupg" --batch --import "$temporary/dropbear-key-2015.asc" >/dev/null 2>&1
fingerprint=$(gpg --homedir "$gnupg" --batch --with-colons --fingerprint |
  awk -F: '$1 == "fpr" { print $10; exit }')
[[ $fingerprint == "$EXPECTED_FPR" ]] || { echo "unexpected Dropbear signing-key fingerprint" >&2; exit 3; }
gpg --homedir "$gnupg" --batch --verify "$temporary/SHA256SUM.asc" >/dev/null 2>&1 || {
  echo "Dropbear checksum list signature verification failed" >&2; exit 3;
}
gpg --homedir "$gnupg" --batch --verify "$temporary/$ARCHIVE.asc" "$temporary/$ARCHIVE" >/dev/null 2>&1 || {
  echo "Dropbear release signature verification failed" >&2; exit 3;
}
grep -Fq "$EXPECTED_SHA" "$temporary/SHA256SUM.asc" || {
  echo "signed Dropbear checksum list does not contain the pinned archive hash" >&2; exit 3;
}

for file in "$ARCHIVE" "$ARCHIVE.asc" SHA256SUM.asc dropbear-key-2015.asc; do
  install -m 0644 "$temporary/$file" "$OUT/$file"
done
echo "Verified Dropbear 2026.95 signatures, pinned checksum, and key fingerprint $EXPECTED_FPR"
