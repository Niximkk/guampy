#!/usr/bin/env bash
set -euo pipefail

: "${GUAMP_BASH_COMPLETION_DIR:?Set GUAMP_BASH_COMPLETION_DIR to a new local output directory}"
[[ ! -e "$GUAMP_BASH_COMPLETION_DIR" ]] || {
	echo "Output path already exists; choose a new GUAMP_BASH_COMPLETION_DIR" >&2
	exit 1
}
mkdir -m 0700 -p "$GUAMP_BASH_COMPLETION_DIR"

version=2.16.0
archive="bash-completion-$version.tar.xz"
base="https://github.com/scop/bash-completion/releases/download/$version"
archive_sha256=3369bd5e418a75fb990863925aed5b420398acebb320ec4c0306b3eae23f107a
core_sha256=f347b832c91d44358bb335e69fa7576241d67040795a1a4d8897317c739d35b1
compat_sha256=ffe73ddfefc93936eae2a8aac8a3f749da8ed160485717393a272e84f9c754e2
license_sha256=8177f97513213526df2cf6184d8ff986c675afb514d4e68a404010521b880643

verify_sha256() {
	local expected=$1 file=$2 actual
	actual=$(sha256sum "$file") || return 1
	actual=${actual%% *}
	[[ $actual == "$expected" ]]
}

temporary=$(mktemp -d "${TMPDIR:-/tmp}/guampy-bash-completion.XXXXXX")
trap 'rm -rf "$temporary"' EXIT
curl --fail --location --retry 3 --output "$temporary/$archive" "$base/$archive"
curl --fail --location --retry 3 --output "$temporary/sha256sums.txt" "$base/sha256sums.txt"

listed_sha256=$(awk -v name="$archive" '$2 == name { print $1 }' "$temporary/sha256sums.txt")
[[ $listed_sha256 == "$archive_sha256" ]] || {
	echo "Upstream checksum manifest did not match the pinned $archive checksum" >&2
	exit 1
}
verify_sha256 "$archive_sha256" "$temporary/$archive" || {
	echo "Checksum mismatch for $archive" >&2
	exit 1
}

tar -xJf "$temporary/$archive" -C "$temporary" \
	"bash-completion-$version/bash_completion" \
	"bash-completion-$version/bash_completion.d/000_bash_completion_compat.bash" \
	"bash-completion-$version/COPYING"
install -m 0644 "$temporary/bash-completion-$version/bash_completion" \
	"$GUAMP_BASH_COMPLETION_DIR/bash_completion"
install -m 0644 \
	"$temporary/bash-completion-$version/bash_completion.d/000_bash_completion_compat.bash" \
	"$GUAMP_BASH_COMPLETION_DIR/000_bash_completion_compat.bash"
install -m 0644 "$temporary/bash-completion-$version/COPYING" \
	"$GUAMP_BASH_COMPLETION_DIR/COPYING"

verify_sha256 "$core_sha256" "$GUAMP_BASH_COMPLETION_DIR/bash_completion" || {
	echo 'Extracted bash-completion core checksum mismatch' >&2
	exit 1
}
verify_sha256 "$compat_sha256" "$GUAMP_BASH_COMPLETION_DIR/000_bash_completion_compat.bash" || {
	echo 'Extracted bash-completion compatibility checksum mismatch' >&2
	exit 1
}
verify_sha256 "$license_sha256" "$GUAMP_BASH_COMPLETION_DIR/COPYING" || {
	echo 'Extracted bash-completion license checksum mismatch' >&2
	exit 1
}
printf 'Verified bash-completion %s core, compatibility layer, and license in %s\n' \
	"$version" "$GUAMP_BASH_COMPLETION_DIR"
