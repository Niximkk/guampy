#!/system/bin/sh
# Install defaults without replacing existing interactive state or credentials.
set -eu
BASE=/data/adb/homeserver
SSH="$BASE/ssh"
TEMPLATE="$SSH/share/shell"
HOME_DIR="$SSH/home"
umask 077

[ "$(id -u)" = 0 ] || { echo 'Run as root through Magisk su.' >&2; exit 1; }
[ -d "$TEMPLATE" ] || { echo "Missing staged templates: $TEMPLATE" >&2; exit 1; }
mkdir -p "$HOME_DIR" "$HOME_DIR/.ssh" "$HOME_DIR/.docker/cli-plugins" \
	"$HOME_DIR/.bash_completion.d" "$HOME_DIR/.bash_completion.d/completions" \
	"$HOME_DIR/.bash_completion.d/bash_completion.d"
chown 0:0 "$HOME_DIR" "$HOME_DIR/.ssh" "$HOME_DIR/.docker" \
	"$HOME_DIR/.docker/cli-plugins" "$HOME_DIR/.bash_completion.d" \
	"$HOME_DIR/.bash_completion.d/completions" "$HOME_DIR/.bash_completion.d/bash_completion.d"
chmod 0700 "$HOME_DIR" "$HOME_DIR/.ssh" "$HOME_DIR/.docker" \
	"$HOME_DIR/.docker/cli-plugins" "$HOME_DIR/.bash_completion.d" \
	"$HOME_DIR/.bash_completion.d/completions" "$HOME_DIR/.bash_completion.d/bash_completion.d"

copy_if_missing() {
	source=$1
	target=$2
	mode=$3
	if [ -e "$target" ] || [ -L "$target" ]; then return 0; fi
	tmp="$target.guampy.$$"
	cp "$source" "$tmp"
	chown 0:0 "$tmp"
	chmod "$mode" "$tmp"
	if [ -e "$target" ] || [ -L "$target" ]; then
		rm -f "$tmp"
	else
		mv "$tmp" "$target"
	fi
}

for name in .profile .bashrc .inputrc; do
	copy_if_missing "$TEMPLATE/$name" "$HOME_DIR/$name" 0600
done
if [ ! -e "$HOME_DIR/.bash_profile" ] && [ ! -L "$HOME_DIR/.bash_profile" ] &&
		[ ! -e "$HOME_DIR/.bash_login" ] && [ ! -L "$HOME_DIR/.bash_login" ]; then
	copy_if_missing "$TEMPLATE/.bash_profile" "$HOME_DIR/.bash_profile" 0600
else
	echo 'Existing Bash login profile retained; ensure it sources ~/.profile to load Guampy defaults.'
fi
if [ -f "$TEMPLATE/bash_completion" ]; then
	copy_if_missing "$TEMPLATE/bash_completion" "$HOME_DIR/.bash_completion.d/bash_completion" 0600
fi
if [ -f "$TEMPLATE/bash_completion.d/000_bash_completion_compat.bash" ]; then
	copy_if_missing "$TEMPLATE/bash_completion.d/000_bash_completion_compat.bash" \
		"$HOME_DIR/.bash_completion.d/bash_completion.d/000_bash_completion_compat.bash" 0600
fi
if [ -f "$TEMPLATE/completions/docker" ]; then
	copy_if_missing "$TEMPLATE/completions/docker" "$HOME_DIR/.bash_completion.d/completions/docker" 0600
fi
if [ ! -e "$HOME_DIR/.bash_history" ] && [ ! -L "$HOME_DIR/.bash_history" ]; then
	: > "$HOME_DIR/.bash_history"
	chown 0:0 "$HOME_DIR/.bash_history"
	chmod 0600 "$HOME_DIR/.bash_history"
fi

plugin="$HOME_DIR/.docker/cli-plugins/docker-compose"
compose="$BASE/lab/bin/docker-compose"
if [ -x "$compose" ]; then
	if [ -L "$plugin" ]; then
		[ "$(readlink "$plugin")" = "$compose" ] || { echo "Refusing to replace existing Compose plugin link: $plugin" >&2; exit 1; }
	elif [ -e "$plugin" ]; then
		echo "Refusing to replace existing Compose plugin: $plugin" >&2
		exit 1
	else
		ln -s "$compose" "$plugin"
	fi
fi

if [ ! -e "$SSH/guampy-version" ] && [ ! -L "$SSH/guampy-version" ]; then
	printf '%s\n' development > "$SSH/guampy-version"
	chown 0:0 "$SSH/guampy-version"
	chmod 0600 "$SSH/guampy-version"
fi
echo 'Shell defaults installed; existing user files and SSH credentials were preserved.'
