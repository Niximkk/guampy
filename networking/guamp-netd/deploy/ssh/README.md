# Native Android SSH administration

Guampy builds Dropbear for Android ARM64 and can provide an optional native
Bash 5.3 shell with GNU Readline 8.3. It runs directly on Android's host
kernel. It does not use Termux, PRoot, chroot, or a virtual machine, and it
does not modify `/system` or `/vendor`.

## Login model

Dropbear retains the existing `root` login and its password and public-key
authentication paths. A second login name can be enabled explicitly with
`configure-admin-username.sh USERNAME`. The configured name is an alias for
UID 0 and GID 0, not a separate or isolated Linux user. It shares the existing
Dropbear password verifier and authorized-key file, so either login name has
the same administrative authority. The public source and staged defaults do
not choose a username.

The alias configuration is accepted only from the root-owned regular file
`/data/adb/homeserver/ssh/admin-username`, with mode `0600` and a restricted
lowercase username syntax. Android account lookup is limited to `root` and
the configured alias; unknown names are rejected. The synthetic alias uses
the native `guampy-shell` launcher. It starts Bash as a login shell and falls
back to `/system/bin/sh` if Bash is missing. The original `root` entry keeps
the Android shell for recovery.

## Persistent interactive environment

The alias uses `/data/adb/homeserver/ssh/home` as its persistent home. The
setup helper creates `.profile`, `.bashrc`, `.inputrc`, `.bash_history`,
`.ssh`, and Docker config/completion directories only when missing. Existing
shell files, history, `.ssh` content, Dropbear host keys, authorized keys, and
the password verifier are retained. Dropbear's existing authorized-key path
remains `/data/adb/homeserver/ssh/authorized_keys`; it is shared by the root
and alias logins.

For interactive PTY sessions, the launcher starts Bash as a login shell. GNU
Readline provides line editing, Ctrl+R reverse history search, Tab completion,
and terminal resize handling. History is appended to the persistent file.
Non-interactive remote commands and SCP run through Bash without loading the
interactive `.bashrc` or printing a MOTD. If Bash is absent, the launcher uses
the Android shell fallback. No SFTP subsystem is built; SCP remains the file
transfer method.

The environment sets `HOME`, `SHELL`, `PATH`, `TERM`, UTF-8 locale defaults,
`DOCKER_HOST`, and `DOCKER_CONFIG`. `docker` and `docker-compose` wrappers use
the existing Guampy binaries and socket. The setup helper registers Compose
v2 as the Docker CLI plugin without replacing an existing conflicting plugin.
Docker command completion uses the pinned Docker CLI completion plus the
upstream bash-completion 2.16.0 core and compatibility layer. The framework is
initialized for interactive sessions; its native loader loads the Docker
completion file on the first Docker completion request. This provides the
upstream `_get_comp_words_by_ref`, `_filedir`, and related functions rather
than local substitutes. Compose plugin completion is handled by Docker's
completion script. A `bb` shell function calls Guampy's BusyBox directly
instead of shadowing Android command names.

### SSH-only prompt hostname

The prompt and interactive MOTD use a persistent Guampy-specific hostname.
With no override, Guampy uses Android's current hostname when it is a valid
ASCII hostname, and otherwise displays `android`. This setting does not
change Android's hostname, WLAN configuration, or Tailscale identity.

As root, configure an override with:

```sh
/data/adb/homeserver/ssh/configure-prompt-hostname.sh HOSTNAME
```

The accepted value is 1–63 lowercase ASCII letters or digits with optional
interior hyphens. The helper writes a root-owned mode-0600 file atomically;
shell metacharacters, whitespace, uppercase characters, and control/escape
bytes are rejected. To return to the validated Android-hostname default, run:

```sh
/data/adb/homeserver/ssh/configure-prompt-hostname.sh --reset
```

`--reset` retains the former override in a timestamped file in the SSH
configuration directory. Set this independently on each installation; no
personal username or hostname is included in the public defaults.

The optional MOTD is limited to interactive PTY logins and prints the Guampy
version file, Android release, architecture, and kernel release dynamically.
Its lines are `Guampy VERSION`, `Android RELEASE | ARCH | Linux KERNEL`, and
`Host: HOSTNAME`. The device version value is read from the persistent version
file, which should contain one version line. The repository root `VERSION`
file is canonical for a release, and runtime staging copies it into the
device's `ssh/guampy-version` metadata file. Manual setup without a staged
release keeps the `development` fallback.
It also prints the SSH-only prompt hostname described above.
Set `GUAMP_SSH_MOTD=0` near the top of the persistent `.bashrc` to disable it.
It uses only Android system utilities and Bash built-ins.

### Multiline paste and terminal clients

Readline bracketed paste remains enabled in both `.bashrc` and `.inputrc`.
That mode lets Readline treat a delimited paste as pasted text instead of
interpreting embedded editing-key sequences. Do not disable it or change PTY
termios flags globally to work around a client-specific paste symptom.

GNU Readline 8.3 displays an embedded line feed as `^J` when its terminal
capabilities do not include cursor-up (`up`). Its redisplay code can represent
the embedded newline as a screen line break when that capability is available.
Android has no terminfo database, and this Bash build uses Readline's bundled
termcap implementation. Windows OpenSSH reports `TERM=xterm-256color`, but that
name alone does not provide capabilities on Android. In a controlled comparison
using the same Windows OpenSSH client, Ubuntu's terminfo-backed Bash displayed
the paste as two lines while Android displayed `^J` until `up` was supplied.

The Guampy profile now supplies a minimal ANSI termcap entry for xterm, screen,
and tmux terminal names when `TERMCAP` is unset. It adds only `up=\E[A`, uses
the upstream termcap interface, and leaves an operator-provided `TERMCAP`
untouched. This makes multiline paste render as visible lines without changing
Readline's bracketed-paste mode, termios flags, or execution behavior. Pasted
commands remain editable and are not run until Enter is pressed. Other
terminal types are unchanged and may retain the `^J` display if they lack an
equivalent cursor-up capability.

On the reference Moto G9 Play, a two-command paste through Windows OpenSSH
rendered as two editable lines and was canceled without execution. Arrow-key
editing, insertion and deletion, Ctrl+R history search, Tab completion, and a
live PTY resize from 24x80 to 32x96 worked with the capability enabled. The
PowerShell clipboard UI itself was not automated; its line-ending translation
may still vary by client. The PTY retained canonical input, signal handling,
echo, and `icrnl`.

Interactive testing confirmed Enter, Ctrl+C, Ctrl+D, Ctrl+R, arrow-key history
navigation, and filename Tab completion. Docker subcommand, container-name,
image-name, `docker compose`, and `docker-compose` completions passed after
installing the pinned upstream framework. Docker completion is loaded only
when requested. Remote commands and SCP remain non-interactive and do not
print the MOTD.

## Build and stage

Build the native login-shell launcher with NDK r21e:

```sh
GUAMP_ANDROID_NDK=/opt/android-ndk-r21e \
./networking/guamp-netd/deploy/ssh/build-shell-launcher.sh
```

The script compiles `guampy-shell.c` for Android ARM64, verifies the ELF
machine and system-library dependencies, and writes `bin/guampy-shell`. It
normalizes Dropbear's login-shell invocation before executing Bash.

Build Bash 5.3 patch level 20 and bundled GNU Readline 8.3 with the pinned
patches and NDK r21e:

```sh
GUAMP_ANDROID_NDK=/opt/android-ndk-r21e \
GUAMP_BUILD_DIR="$PWD/build/bash-5.3p20-aarch64" \
./networking/guamp-netd/deploy/ssh/build-bash.sh
```

`build-bash.sh` verifies the archive and patch checksums and GPG signatures.
The patch key fingerprint is pinned in the script and documented in
[`docs/UPSTREAM.md`](../../../../docs/UPSTREAM.md). Dropbear uses the Android
compatibility, configurable alias, and custom PBKDF2 authentication patches;
follow the exact source inputs and command in [`BUILDING.md`](../../../../BUILDING.md).

Fetch the Docker CLI completion and bash-completion framework as separate,
checksum-verified inputs:

```sh
GUAMP_COMPLETION_DIR="$PWD/build/ssh-completion" \
./scripts/fetch-ssh-docker-completion.sh
```

```sh
GUAMP_BASH_COMPLETION_DIR="$PWD/build/ssh-bash-completion" \
./scripts/fetch-ssh-bash-completion.sh
```

Pass the framework output directory as `GUAMP_BASH_COMPLETION_DIR`, the
Docker completion output as `GUAMP_DOCKER_COMPLETION`, the built Bash as
`GUAMP_BASH`, and the launcher as `GUAMP_SHELL_LAUNCHER` to
`scripts/stage-android-runtime.sh`. Both completion inputs must be supplied
together. The stage is host-side and does not contact the device. Review
hashes and files before any separate deployment.

## Device deployment and recovery

Before changing the active SSH service, back up the existing SSH directory,
Dropbear binaries, Magisk supervisor, host keys, authorized keys, and password
verifier to protected off-device storage. Stage and inspect a complete new
copy first. Keep an independent ADB root shell available throughout testing.
The generic deployment helpers are copied into the stage:

```sh
/data/adb/homeserver/ssh/configure-shell-environment.sh
/data/adb/homeserver/ssh/configure-admin-username.sh USERNAME
```

Run these as root after placing the staged files. Shell setup copies only
missing defaults, including the bash-completion core, compatibility layer,
and Docker completion. The alias helper refuses to overwrite an existing alias;
`disable` moves its configuration to a retained `.disabled.*` file. Preserve
the host keys, authorized keys, password verifier, all Docker volumes, runtime
configuration, and Tailscale state. Keep the Android `root` login available
until alias, password, public-key, interactive, remote-command, and SCP tests
have passed. SELinux must remain Enforcing.

Dropbear continues to run under the existing Magisk service supervisor. Its
listener and host-service publication configuration are unchanged by the
login-shell launcher, so dynamic WLAN and Tailscale publication continue to use the
existing `guamp-netd` integration. Do not remove a recovery route or change
network publication during shell validation.

If a future rollout fails, keep the ADB root shell open and restore the
pre-change Dropbear binaries and supervisor from the verified backup before
starting the previous supervisor. Restore only files that were replaced; do
not overwrite host keys, authorized keys, or the password verifier when they
remain unchanged. Keep the backup until the original root login and SSH
publication are verified. On-device restart and rollback are deliberately not
automated by the host build scripts.

## Validation boundary

Build checks prove source pins, signatures, patch application, and ARM64 ELF
linkage locally. On the reference Moto G9 Play (Android 11 ARM64), hardware
checks confirmed public-key login for the configured alias and `root`, UID 0,
unknown-user rejection, incorrect-password rejection, interactive Bash and
MOTD, filename Tab completion, Ctrl+R, persistent history, terminal resize,
Docker and Compose commands, quiet remote commands, and SCP upload/download.
A Dropbear supervisor restart recovered a single listener. The existing host
key, authorized key, and password-verifier file hashes matched the protected
pre-change backup.
The four expected containers remained active, Pi-hole DNS A/AAAA queries
passed over UDP/TCP via WLAN, Portainer and Pi-hole Web responded, Tailscale
reported its self node online, and SELinux remained Enforcing.

The operator manually validated successful password authentication with
Windows OpenSSH while public-key authentication was disabled; no credential
was recorded. The verifier itself was preserved and an incorrect password
was rejected. Tailnet peer access, DNS
from an external peer, exit-node forwarding, and subnet routing were not
validated by these WLAN tests. See the [reproducibility matrix](../../../../docs/reproducibility/MATRIX.md)
for component-specific evidence.

On the reference Moto G9 Play, the prompt-hostname helper was deployed and
configured; the prompt and interactive MOTD showed the override. Valid and
invalid hostname inputs were checked, including shell metacharacters and
terminal control bytes. SSH public-key login succeeded for the configured
administrative alias and the `root` recovery login; both ran as UID 0, and an
unknown login name was rejected. Non-interactive command execution and a
Windows OpenSSH SCP upload/download round trip passed. The persistent history
file retained prior contents and a new command across sessions. Docker CLI
and Docker Compose commands succeeded. After installing bash-completion
2.16.0, Docker top-level and container subcommands, live container names,
image names, `docker compose`, and the `docker-compose` wrapper all completed
without helper errors. Filename completion, Ctrl+R history search, and
bracketed paste remained functional. During the MOTD formatting check, the
version file on the device contained an unintended trailing `n`; the formatter
was confirmed to emit real line feeds, and the device metadata was corrected.
The MOTD format now explicitly labels the dynamic Android release. A Windows
OpenSSH PTY showed the expected three-line MOTD and configured SSH-only prompt
hostname. The hostname was changed through the existing helper; Android's
global hostname remained unchanged. The per-device hostname is not in public
defaults.

Portainer returned HTTP 200; Pi-hole Web returned HTTP 302 followed by HTTP
200; Pi-hole DNS resolved A and AAAA records. Pi-hole, Portainer, Tailscale,
and Snowflake containers remained running. Dropbear and guamp-netd retained
their existing single processes and listeners. The authorized-key file, SSH
host key, and password-verifier hashes were unchanged. SELinux remained
Enforcing. Android's global hostname remained unchanged. A terminal resize
event was not exercised during this update; the session reported 24×80.
For shell initialization cost, the same 30-launch `bash --login -i -c :` loop
measured 0.579 seconds before and 0.620 and 0.641 seconds after the framework
was added. This is approximately 1.4–2.1 ms extra per launch; Docker's
completion file itself is loaded only when completion is requested.
External tailnet peer access, exit-node forwarding, and subnet routing remain
unvalidated. See the [reproducibility matrix](../../../../docs/reproducibility/MATRIX.md)
for the broader evidence boundary.
