package main

import (
	"path/filepath"
	"syscall"
	"testing"
)

// TestTheDataDirectoryIsHeldWhileTheLockFileIsReadElsewhere: what holds the
// lock file open sharing reads alone, as backup and antivirus tools may,
// keeps no service from holding the data directory.
func TestTheDataDirectoryIsHeldWhileTheLockFileIsReadElsewhere(t *testing.T) {
	dir := t.TempDir()
	path, err := syscall.UTF16PtrFromString(filepath.Join(dir, lockFile))
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(path, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(h)
	release, err := lockData(dir)
	if err != nil {
		t.Fatalf("the lock file read elsewhere: %v", err)
	}
	if err := release(); err != nil {
		t.Error(err)
	}
}
