package fork

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// ErrExists is returned when a new output would replace an existing file and
// overwriting was not requested.
var ErrExists = errors.New("already exists")

// ExistsError describes an output path that already exists.
type ExistsError struct {
	Path string
}

func (e *ExistsError) Error() string {
	return fmt.Sprintf("%s already exists; nothing was written (pass --overwrite, or overwrite/force in the API, to replace it)", e.Path)
}

func (e *ExistsError) Unwrap() error { return ErrExists }

// CheckNewOutput reports an *ExistsError when path already exists (including
// as a symlink or directory). A missing path is fine.
func CheckNewOutput(path string) error {
	_, err := os.Lstat(path)
	if err == nil {
		return &ExistsError{Path: path}
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// CheckNewSidecars reports an error when an AppleDouble sidecar for path
// already exists. Writing a new file at path would otherwise replace that
// sidecar's metadata.
func CheckNewSidecars(path string) error {
	for _, c := range SidecarCandidates(path) {
		if err := CheckNewOutput(c.Path); err != nil {
			if errors.Is(err, ErrExists) {
				return fmt.Errorf("sidecar %w", err)
			}
			return err
		}
	}
	return nil
}

// WriteOutput writes data to path through a temporary file in the same
// directory. With overwrite false the finished file is linked into place, so
// an existing file is never replaced, even if another process creates it
// between the check and the write. With overwrite true the finished file
// replaces the destination in one rename, so a failed write leaves the
// original untouched.
func WriteOutput(path string, data []byte, mode os.FileMode, overwrite bool) error {
	return WriteOutputFrom(path, mode, overwrite, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

// WriteOutputFrom is WriteOutput for content produced by a writer function.
func WriteOutputFrom(path string, mode os.FileMode, overwrite bool, write func(io.Writer) error) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".resfork-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := write(tmp); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, mode); err != nil {
		return err
	}
	return CommitTemp(name, path, overwrite)
}

// CommitTemp moves a finished temporary file to path. Without overwrite it
// uses a hard link, which fails if path already exists; the temporary file is
// left for the caller to remove.
func CommitTemp(tmp, path string, overwrite bool) error {
	if overwrite {
		if st, err := os.Lstat(path); err == nil && st.IsDir() {
			return fmt.Errorf("%s is a directory", path)
		}
		return os.Rename(tmp, path)
	}
	err := os.Link(tmp, path)
	if err == nil {
		return nil
	}
	if errors.Is(err, fs.ErrExist) {
		return &ExistsError{Path: path}
	}
	// Some filesystems do not support hard links. Fall back to an exclusive
	// create, which still refuses to replace an existing file.
	var lerr *os.LinkError
	if errors.As(err, &lerr) && (errors.Is(lerr.Err, errors.ErrUnsupported) || errors.Is(lerr.Err, syscall.EPERM) || errors.Is(lerr.Err, syscall.EXDEV)) {
		return copyExclusive(tmp, path)
	}
	return err
}

func copyExclusive(tmp, path string) error {
	src, err := os.Open(tmp)
	if err != nil {
		return err
	}
	defer src.Close()
	st, err := src.Stat()
	if err != nil {
		return err
	}
	dst, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, st.Mode().Perm())
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return &ExistsError{Path: path}
		}
		return err
	}
	_, cerr := io.Copy(dst, src)
	if cerr == nil {
		cerr = dst.Sync()
	}
	if closeErr := dst.Close(); cerr == nil {
		cerr = closeErr
	}
	if cerr != nil {
		os.Remove(path)
		return cerr
	}
	return nil
}
