//go:build linux

package archive

import (
	"syscall"
	"unsafe"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

func setMetadataXattr(path string, blob []byte) error {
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

// removeMetadataXattrs drops Netatalk metadata and resource fork xattrs so
// that fork.Load falls back to an AppleDouble sidecar.
func removeMetadataXattrs(path string) error {
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return err
	}
	for _, name := range []string{fork.XattrMetadata, fork.XattrResourceFork} {
		a, err := syscall.BytePtrFromString(name)
		if err != nil {
			return err
		}
		_, _, e := syscall.Syscall(syscall.SYS_REMOVEXATTR, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(a)), 0)
		if e != 0 && e != syscall.ENODATA && e != syscall.ENOTSUP {
			return e
		}
	}
	return nil
}
