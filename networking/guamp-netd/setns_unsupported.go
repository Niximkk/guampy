//go:build !linux || (!amd64 && !arm64)

package main

const setnsSyscallNumber = 0
