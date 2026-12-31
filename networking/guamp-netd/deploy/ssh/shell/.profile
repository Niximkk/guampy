# Persistent profile for Guampy SSH administration.
export HOME="${HOME:-/data/adb/homeserver/ssh/home}"
export PATH="/data/adb/homeserver/ssh/bin:/data/adb/homeserver/bin:/data/adb/homeserver/lab/bin:/system/bin:/system/xbin"
export DOCKER_HOST="${DOCKER_HOST:-unix:///data/adb/homeserver/lab/run/docker.sock}"
export DOCKER_CONFIG="${DOCKER_CONFIG:-$HOME/.docker}"
export LANG="${LANG:-C.UTF-8}"
export LC_CTYPE="${LC_CTYPE:-C.UTF-8}"
GUAMP_SSH_PROMPT_HOSTNAME=$(/data/adb/homeserver/ssh/bin/guampy-hostname 2>/dev/null || :)
[ -n "$GUAMP_SSH_PROMPT_HOSTNAME" ] || GUAMP_SSH_PROMPT_HOSTNAME=android
export GUAMP_SSH_PROMPT_HOSTNAME

if [ -n "${BASH_VERSION:-}" ]; then
	case $- in
		*i*) [ -r "$HOME/.bashrc" ] && . "$HOME/.bashrc" ;;
	esac
fi
