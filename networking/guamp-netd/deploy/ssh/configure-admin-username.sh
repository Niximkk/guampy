#!/system/bin/sh
# Configure the one synthetic administrative SSH login alias.
set -eu
umask 077
SSH=/data/adb/homeserver/ssh
target="$SSH/admin-username"
[ "$(id -u)" = 0 ] || { echo 'Run as root through Magisk su.' >&2; exit 1; }
[ "$#" -eq 1 ] || { echo "Usage: $0 USERNAME (or 'disable')" >&2; exit 2; }
name=$1
if [ "$name" = disable ]; then
	if [ -e "$target" ] || [ -L "$target" ]; then
		[ -f "$target" ] && [ "$(stat -c %u "$target")" = 0 ] && [ "$(stat -c %a "$target")" = 600 ] || {
			echo 'Refusing to remove an unexpected alias configuration file.' >&2
			exit 1
		}
		backup="$target.disabled.$(date +%s)"
		[ ! -e "$backup" ] || { echo 'Disabled alias backup already exists.' >&2; exit 1; }
		mv "$target" "$backup"
	fi
	echo 'Administrative alias disabled and its configuration retained; root login remains available.'
	exit 0
fi
case "$name" in ''|[!a-z_]*|*[!a-z0-9_-]*) echo 'Username must use lowercase ASCII letters, digits, underscore, or hyphen and start with a letter or underscore.' >&2; exit 2 ;; esac
[ "${#name}" -le 32 ] || { echo 'Username exceeds 32 characters.' >&2; exit 2; }
[ "$name" != root ] || { echo 'root is reserved for the existing recovery login.' >&2; exit 2; }
mkdir -p "$SSH"
if [ -e "$target" ] || [ -L "$target" ]; then
	if [ -f "$target" ] && [ ! -L "$target" ] &&
			[ "$(stat -c %u "$target" 2>/dev/null)" = 0 ] &&
			[ "$(stat -c %a "$target" 2>/dev/null)" = 600 ]; then
		expected_size=$((${#name} + 1))
		actual_size=$(wc -c < "$target" | tr -d '[:space:]')
		if [ "$actual_size" = "$expected_size" ] && [ "$(cat "$target")" = "$name" ]; then
			echo 'Administrative login alias is already configured.'
			exit 0
		fi
	fi
	echo 'An alias configuration already exists; back it up and explicitly disable it before replacement.' >&2
	exit 1
fi
tmp="$SSH/.admin-username.$$"
printf '%s\n' "$name" > "$tmp"
chown 0:0 "$tmp"
chmod 0600 "$tmp"
mv -f "$tmp" "$target"
chown 0:0 "$target"
chmod 0600 "$target"
echo 'Administrative login alias configured.'
