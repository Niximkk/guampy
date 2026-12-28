#!/bin/sh
# Add Android AID_INET (GID 3003) to selected in-container users.
# Mount this as an early root startup hook for images that drop privileges
# through initgroups(), for example /etc/cont-init.d/05-guamp-android-inet.sh.
# GUAMP_INET_USERS is a whitespace-separated list of existing account names.
set -eu

GROUP_FILE=${1:-/etc/group}
PASSWD_FILE=${2:-/etc/passwd}
USERS=${GUAMP_INET_USERS:-}
GID=3003

[ "$(id -u)" = 0 ] || {
	echo "guamp-android-inet-groups: must run as root" >&2
	exit 1
}
[ -n "$USERS" ] || exit 0
[ -f "$GROUP_FILE" ] && [ -f "$PASSWD_FILE" ] || {
	echo "guamp-android-inet-groups: group/passwd file missing" >&2
	exit 1
}

for user in $USERS; do
	case "$user" in
		*[!A-Za-z0-9_.-]*|"" )
			echo "guamp-android-inet-groups: invalid account name" >&2
			exit 1
			;;
	esac
	awk -F: -v u="$user" '$1 == u { found=1 } END { exit !found }' "$PASSWD_FILE" || {
		echo "guamp-android-inet-groups: account not found: $user" >&2
		exit 1
	}
	if awk -F: -v u="$user" -v g="$GID" '
		$3 == g {
			n = split($4, members, ",")
			for (i = 1; i <= n; i++) if (members[i] == u) found=1
		}
		END { exit !found }
	' "$GROUP_FILE"; then
		continue
	fi

	tmp="$GROUP_FILE.guamp.$$"
	trap 'rm -f "$tmp"' 0 HUP INT TERM
	awk -F: -v u="$user" -v g="$GID" '
		BEGIN { OFS=":" }
		$3 == g {
			found=1
			n = split($4, members, ",")
			seen=0
			for (i = 1; i <= n; i++) if (members[i] == u) seen=1
			if (!seen) $4 = ($4 == "" ? u : $4 "," u)
		}
		{ print }
		END { if (!found) print "guamp-inet", "x", g, u }
	' "$GROUP_FILE" > "$tmp"
	chmod 0644 "$tmp"
	chown 0:0 "$tmp" 2>/dev/null || true
	mv -f "$tmp" "$GROUP_FILE"
	trap - 0 HUP INT TERM
done
