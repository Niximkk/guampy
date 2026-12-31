# Persistent, interactive-only Guampy shell settings.
case $- in *i*) ;; *) return ;; esac

HISTFILE="$HOME/.bash_history"
HISTSIZE=2000
HISTFILESIZE=4000
shopt -s histappend checkwinsize
HISTCONTROL=ignoredups:ignorespace
export HISTFILE HISTSIZE HISTFILESIZE HISTCONTROL

# Readline already provides reverse history search and filename completion.
bind 'set enable-bracketed-paste on' 2>/dev/null || :
bind 'set completion-ignore-case on' 2>/dev/null || :
bind 'set show-all-if-ambiguous on' 2>/dev/null || :

if [ -r "$HOME/.bash_completion.d/bash_completion" ]; then
	BASH_COMPLETION_USER_DIR="$HOME/.bash_completion.d"
	BASH_COMPLETION_COMPAT_DIR="$HOME/.bash_completion.d/bash_completion.d"
	BASH_COMPLETION_USER_FILE=/dev/null
	. "$HOME/.bash_completion.d/bash_completion"

	_guamp_docker_compose_complete() {
		_comp_load docker || return 1
		local -a original_words=("${COMP_WORDS[@]}")
		local original_cword=$COMP_CWORD
		local original_line=$COMP_LINE
		local original_point=$COMP_POINT
		COMP_WORDS=(docker compose "${original_words[@]:1}")
		COMP_CWORD=$((original_cword + 1))
		COMP_LINE=${COMP_LINE/docker-compose/docker compose}
		_docker
		COMP_WORDS=("${original_words[@]}")
		COMP_CWORD=$original_cword
		COMP_LINE=$original_line
		COMP_POINT=$original_point
	}
	complete -F _guamp_docker_compose_complete docker-compose
fi

if shopt -q login_shell && [ "${GUAMP_SSH_MOTD:-1}" = 1 ] && [ -t 0 ] && [ -t 1 ]; then
	"/data/adb/homeserver/ssh/bin/guampy-motd"
fi

if [ -n "${TERM:-}" ] && [ "$TERM" != dumb ] && [ -t 1 ]; then
	PS1='\[\e[32m\]${USER:-root}@${GUAMP_SSH_PROMPT_HOSTNAME:-android}\[\e[0m\]:\[\e[36m\]\w\[\e[0m\]# '
else
	PS1='${USER:-root}@${GUAMP_SSH_PROMPT_HOSTNAME:-android}:\w# '
fi
export PS1

# Flush commands after each prompt while retaining history from earlier sessions.
case ";${PROMPT_COMMAND:-};" in
	*';history -a;'*) ;;
	*) PROMPT_COMMAND="history -a${PROMPT_COMMAND:+; $PROMPT_COMMAND}" ;;
esac
export PROMPT_COMMAND

# Keep Android's command names intact; call BusyBox explicitly when needed.
bb() {
	if [ -x /data/adb/magisk/busybox ]; then
		/data/adb/magisk/busybox "$@"
	else
		printf '%s\n' 'Guampy BusyBox is unavailable' >&2
		return 127
	fi
}
