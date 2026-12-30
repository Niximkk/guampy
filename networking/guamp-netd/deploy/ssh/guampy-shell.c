/* Android login-shell launcher for the synthetic Guampy administrator. */
#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

#define GUAMP_BASH "/data/adb/homeserver/ssh/bin/bash"
#define ANDROID_SHELL "/system/bin/sh"

static void run_android_shell(int argc, char **argv) {
	if (argc >= 3 && strcmp(argv[1], "-c") == 0) {
		execl(ANDROID_SHELL, "sh", "-c", argv[2], (char *)NULL);
	} else {
		execl(ANDROID_SHELL, "-sh", (char *)NULL);
	}
	fprintf(stderr, "guampy-shell: cannot start Android shell: %s\n", strerror(errno));
	_exit(127);
}

int main(int argc, char **argv) {
	if (access(GUAMP_BASH, X_OK) != 0) {
		run_android_shell(argc, argv);
	}

	if (setenv("SHELL", GUAMP_BASH, 1) != 0) {
		fprintf(stderr, "guampy-shell: cannot set SHELL: %s\n", strerror(errno));
		return 126;
	}

	if (argc >= 2 && strcmp(argv[1], "-c") == 0) {
		char *command_argv[] = { "bash", "--login", "-c",
			argc >= 3 ? argv[2] : "", NULL };
		execv(GUAMP_BASH, command_argv);
	} else if (argc == 1 || (argc == 2 && argv[1][0] == '-')) {
		/* Dropbear passes a dash-prefixed argv[0] for an interactive login. */
		char *login_argv[] = { "-bash", NULL };
		execv(GUAMP_BASH, login_argv);
	} else {
		char **bash_argv = calloc((size_t)argc + 2, sizeof(*bash_argv));
		if (bash_argv == NULL) {
			fprintf(stderr, "guampy-shell: cannot allocate argument vector\n");
			return 126;
		}
		bash_argv[0] = "bash";
		bash_argv[1] = "--login";
		for (int i = 1; i < argc; i++) {
			bash_argv[i + 1] = argv[i];
		}
		execv(GUAMP_BASH, bash_argv);
	}

	fprintf(stderr, "guampy-shell: cannot start Bash: %s\n", strerror(errno));
	return 127;
}
