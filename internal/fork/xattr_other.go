//go:build !linux

package fork

func getxattr(path, name string) ([]byte, bool, error) { return nil, false, ErrNoXattrSupport }
func setxattr(path, name string, value []byte) error   { return ErrNoXattrSupport }
func removexattr(path, name string) error              { return ErrNoXattrSupport }
func listxattr(path string) ([]string, error)          { return nil, ErrNoXattrSupport }
