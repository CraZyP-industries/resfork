//go:build linux

package hfs

import (
	"syscall"
	"unsafe"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

func writeXattrDates(path string, blob []byte) error {
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return err
	}
	a, err := syscall.BytePtrFromString(fork.XattrMetadata)
	if err != nil {
		return err
	}
	var ptr unsafe.Pointer
	if len(blob) > 0 {
		ptr = unsafe.Pointer(&blob[0])
	}
	_, _, e := syscall.Syscall6(syscall.SYS_SETXATTR,
		uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(a)),
		uintptr(ptr), uintptr(len(blob)), 0, 0)
	if e != 0 {
		return e
	}
	return nil
}
