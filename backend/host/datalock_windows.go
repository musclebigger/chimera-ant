package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"syscall"
)

// errorSharingViolation is Windows' ERROR_SHARING_VIOLATION: the file is
// held open by another, sharing nothing.
const errorSharingViolation syscall.Errno = 32

// lockData takes the data directory dir for this process alone, until
// release is called or the process ends: the lock file in it is held open
// sharing nothing, which Windows lets go of with the process.
func lockData(dir string) (release func() error, err error) {
	path, err := syscall.UTF16PtrFromString(filepath.Join(dir, lockFile))
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(path, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, errorSharingViolation) {
		return nil, fmt.Errorf("%w: %s", errDataInUse, dir)
	}
	if err != nil {
		return nil, err
	}
	return func() error { return syscall.CloseHandle(h) }, nil
}
