package main

import (
	"fmt"
	"os"
	"syscall"
)

type InstanceLock struct {
	file *os.File
}

func AcquireLock(path string) (*InstanceLock, error) {
	fd, err := syscall.Open(
		path,
		syscall.O_CREAT|
			syscall.O_RDWR|
			syscall.O_CLOEXEC|
			syscall.O_NOFOLLOW,
		0600,
	)
	if err != nil {
		return nil, err
	}

	f := os.NewFile(uintptr(fd), path)

	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}

	if !info.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf("lock is not a regular file")
	}

	if err := syscall.Flock(
		fd,
		syscall.LOCK_EX|syscall.LOCK_NB,
	); err != nil {
		f.Close()
		return nil, fmt.Errorf("cannot acquire instance lock: %w", err)
	}

	return &InstanceLock{file: f}, nil
}

func (l *InstanceLock) Close() error {
	return l.file.Close()
}
