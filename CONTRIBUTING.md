# Contributing

Contributions should identify the affected device and pinned upstream revision, describe the observed behavior, and include reproducible commands or sanitized logs where practical. Keep device-specific assumptions explicit.

For Go changes, run `go test -count=1 ./...`, `go test -race -count=1 ./...`, and `go vet ./...` from `networking/guamp-netd`. Run `git diff --check` and shell syntax checks for changed scripts. Do not include generated binaries, device dumps, populated configuration, or private state.

For upstream modifications, keep the patch small, record the exact base commit, and update the corresponding patch file. Preserve upstream copyright and license notices. Do not claim a patch applies or a feature is validated unless it was checked on the stated base/device.

Use placeholders for addresses and credentials. Public issue reports must not contain serial numbers, keys, private container data, or unsanitized logs.
