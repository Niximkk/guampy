#!/system/bin/sh
# Configure only the Guampy SSH prompt and MOTD hostname.
set -eu
umask 077
SSH=/data/adb/homeserver/ssh
target="$SSH/prompt-hostname"

[ "$(id -u)" = 0 ] || { echo 'Run as root through Magisk su.' >&2; exit 1; }
[ "$#" -eq 1 ] || { echo "Usage: $0 HOSTNAME (or --reset)" >&2; exit 2; }
name=$1

valid_hostname() {
	case "$1" in
		''|*[!a-z0-9-]*|-*|*-) return 1 ;;
	esac
	[ "${#1}" -le 63 ]
}

if [ "$name" = --reset ]; then
	if [ -e "$target" ] || [ -L "$target" ]; then
		[ -f "$target" ] && [ ! -L "$target" ] &&
			[ "$(stat -c %u "$target" 2>/dev/null)" = 0 ] &&
			[ "$(stat -c %a "$target" 2>/dev/null)" = 600 ] &&
			[ "$(stat -c %h "$target" 2>/dev/null)" = 1 ] || {
			echo 'Refusing to move an unexpected prompt hostname file.' >&2
			exit 1
		}
		backup="$target.reset.$(date +%s)"
		[ ! -e "$backup" ] || { echo 'Reset backup already exists.' >&2; exit 1; }
		mv "$target" "$backup"
	fi
	echo 'Prompt and MOTD now use the Android hostname; Android networking was not changed.'
	exit 0
fi

valid_hostname "$name" || {
	echo 'Hostname must be 1-63 lowercase ASCII letters, digits, or interior hyphens.' >&2
	exit 2
}
mkdir -p "$SSH"
if [ -e "$target" ] || [ -L "$target" ]; then
	if [ -f "$target" ] && [ ! -L "$target" ] &&
			[ "$(stat -c %u "$target" 2>/dev/null)" = 0 ] &&
			[ "$(stat -c %a "$target" 2>/dev/null)" = 600 ] &&
			[ "$(stat -c %h "$target" 2>/dev/null)" = 1 ]; then
			current=$(cat "$target")
			if [ "$current" = "$name" ] &&
					[ "$(wc -c < "$target" | tr -d '[:space:]')" = "$((${#name} + 1))" ]; then
				echo 'Prompt hostname is already configured.'
				exit 0
			fi
	fi
	echo 'A prompt hostname config exists; use --reset before changing it.' >&2
	exit 1
fi
tmp="$SSH/.prompt-hostname.$$"
printf '%s\n' "$name" > "$tmp"
chown 0:0 "$tmp"
chmod 0600 "$tmp"
mv -f "$tmp" "$target"
chown 0:0 "$target"
chmod 0600 "$target"
echo 'Guampy SSH prompt hostname configured. Android networking was not changed.'
