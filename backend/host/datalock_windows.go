package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"syscall"
	"unsafe"
)

var lockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

const (
	lockfileFailImmediately = 0x1
	lockfileExclusiveLock   = 0x2
	// errorLockViolation is Windows' ERROR_LOCK_VIOLATION: another holds the
	// lock.
	errorLockViolation syscall.Errno = 33
)

// lockData takes the data directory dir for this process alone, until
// release is called or the process ends: an exclusive lock on the lock file
// in it, which Windows lets go of with the process. The file itself is
// shared, so what merely opens it, such as a sync client, an indexer or a
// backup, keeps no service from starting.
func lockData(dir string) (release func() error, err error) {
	path, err := syscall.UTF16PtrFromString(filepath.Join(dir, lockFile))
	if err != nil {
		return nil, err
	}
	// Read alone, which the lock needs, so that what opens the file sharing
	// reads alone, as backup and antivirus tools may, keeps no service from
	// starting either.
	h, err := syscall.CreateFile(path, syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	var ol syscall.Overlapped
	if ok, _, err := lockFileEx.Call(uintptr(h), lockfileExclusiveLock|lockfileFailImmediately, 0, 1, 0, uintptr(unsafe.Pointer(&ol))); ok == 0 {
		syscall.CloseHandle(h)
		if errors.Is(err, errorLockViolation) {
			return nil, fmt.Errorf("%w: %s", errDataInUse, dir)
		}
		return nil, fmt.Errorf("lock %s: %w", dir, err)
	}
	return func() error { return syscall.CloseHandle(h) }, nil
}
