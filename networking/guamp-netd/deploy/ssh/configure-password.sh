#!/system/bin/sh
set -eu
BASE=/data/adb/homeserver/ssh
HASH="$BASE/password.pbkdf2"
TMP="$BASE/.password.pbkdf2.$$"
BIN="$BASE/bin/guamp-ssh-password"

if [ "$(id -u)" != 0 ]; then
    echo 'Execute via su -c /data/adb/homeserver/ssh/configure-password.sh' >&2
    exit 1
fi
if [ ! -x "$BIN" ]; then
    echo "Ferramenta ausente: $BIN" >&2
    exit 1
fi
umask 077
trap 'rm -f "$TMP"' EXIT HUP INT TERM
if ! "$BIN" > "$TMP"; then
    exit 1
fi
if ! grep -Eq '^v1\$210000\$[0-9a-f]{32}\$[0-9a-f]{64}$' "$TMP"; then
    echo 'Hash gerado inválido; nenhuma alteração foi aplicada.' >&2
    exit 1
fi
chown 0:0 "$TMP"
chmod 0600 "$TMP"
mv -f "$TMP" "$HASH"
chown 0:0 "$HASH"
chmod 0600 "$HASH"
echo 'Senha SSH atualizada; somente o hash PBKDF2 foi gravado.'
