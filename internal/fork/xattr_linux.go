//go:build linux

package fork

import (
	"errors"
	"syscall"
	"unsafe"
)

// Linux does not follow symlinks for l*xattr; we use the path variants so a
// symlink to a file is treated like the file, matching how shares are used.

func bytesPtr(b []byte) unsafe.Pointer {
	if len(b) == 0 {
		return unsafe.Pointer(&_zero)
	}
	return unsafe.Pointer(&b[0])
}

var _zero byte

func getxattr(path, name string) ([]byte, bool, error) {
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return nil, false, err
	}
	a, err := syscall.BytePtrFromString(name)
	if err != nil {
		return nil, false, err
	}
	for size := 512; ; {
		buf := make([]byte, size)
		r, _, e := syscall.Syscall6(syscall.SYS_GETXATTR,
			uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(a)),
			uintptr(bytesPtr(buf)), uintptr(len(buf)), 0, 0)
		if e == 0 {
			return buf[:r], true, nil
		}
		switch e {
		case syscall.ERANGE:
			n, _, e2 := syscall.Syscall6(syscall.SYS_GETXATTR,
				uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(a)), 0, 0, 0, 0)
			if e2 != 0 {
				if e2 == syscall.ENODATA {
					return nil, false, nil
				}
				return nil, false, e2
			}
			size = int(n) + 1
			continue
		case syscall.ENODATA:
			return nil, false, nil
		case syscall.EOPNOTSUPP:
			return nil, false, ErrNoXattrSupport
		}
		return nil, false, e
	}
}

func setxattr(path, name string, value []byte) error {
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return err
	}
	a, err := syscall.BytePtrFromString(name)
	if err != nil {
		return err
	}
	_, _, e := syscall.Syscall6(syscall.SYS_SETXATTR,
		uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(a)),
		uintptr(bytesPtr(value)), uintptr(len(value)), 0, 0)
	if e == 0 {
		return nil
	}
	if e == syscall.EOPNOTSUPP {
		return ErrNoXattrSupport
	}
	return e
}

func removexattr(path, name string) error {
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return err
	}
	a, err := syscall.BytePtrFromString(name)
	if err != nil {
		return err
	}
	_, _, e := syscall.Syscall(syscall.SYS_REMOVEXATTR,
		uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(a)), 0)
	if e == 0 || e == syscall.ENODATA {
		return nil
	}
	return e
}

func listxattr(path string) ([]string, error) {
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return nil, err
	}
	for {
		n, _, e := syscall.Syscall(syscall.SYS_LISTXATTR, uintptr(unsafe.Pointer(p)), 0, 0)
		if e != 0 {
			if e == syscall.EOPNOTSUPP {
				return nil, ErrNoXattrSupport
			}
			return nil, e
		}
		if n == 0 {
			return nil, nil
		}
		buf := make([]byte, n)
		n2, _, e := syscall.Syscall(syscall.SYS_LISTXATTR, uintptr(unsafe.Pointer(p)), uintptr(bytesPtr(buf)), uintptr(len(buf)))
		if e == syscall.ERANGE {
			continue
		}
		if e != 0 {
			return nil, e
		}
		var names []string
		start := 0
		for i := 0; i < int(n2); i++ {
			if buf[i] == 0 {
				if i > start {
					names = append(names, string(buf[start:i]))
				}
				start = i + 1
			}
		}
		return names, nil
	}
}

var _ = errors.New
