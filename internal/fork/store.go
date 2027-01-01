package fork

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Xattr names used by Netatalk (ea = sys) and Samba vfs_fruit on Linux.
const (
	XattrMetadata     = "user.org.netatalk.Metadata"
	XattrResourceFork = "user.org.netatalk.ResourceFork"
)

// Sidecar styles.
const (
	StyleDotUnderscore = "dotunderscore" // macOS "._name" next to the file
	StyleAppleDouble   = "appledouble"   // Netatalk ".AppleDouble/name"
)

// Backend names reported by Inspect.
const (
	BackendXattr       = "xattr"
	BackendAppleDouble = "appledouble"
	BackendPlain       = "plain"
)

var (
	// ErrNoXattrSupport means the filesystem or OS cannot store user xattrs.
	ErrNoXattrSupport = errors.New("filesystem does not support extended attributes")
)

// Meta is the Classic Mac metadata of one file.
type Meta struct {
	FinderInfo   FinderInfo
	HasFinder    bool
	ResourceFork []byte
	HasResource  bool
	RealName     string
	Comment      string
	HasComment   bool
	Dates        Dates
	HasDates     bool
	// ProDOS holds AppleDouble entry 11 when the file has one.
	ProDOS    ProDOSInfo
	HasProDOS bool
	// ProDOSRaw keeps the stored bytes when the record has a bad length.
	ProDOSRaw     []byte
	ProDOSInvalid bool
	ProDOSSource  string
}

// Object is everything ResFork knows about one path.
type Object struct {
	Path         string
	Name         string // logical Mac file name
	IsDir        bool
	DataFork     []byte
	DataSize     int64
	Meta         Meta
	Backend      string
	SidecarPath  string
	SidecarStyle string
	Container    string // set when Path itself is .bin/.hqx/.as/AppleDouble
}

// ReadFileLimited reads a file, refusing files larger than max.
func ReadFileLimited(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if st.Size() > max {
		return nil, fmt.Errorf("%s: file too large (%d bytes, limit %d)", path, st.Size(), max)
	}
	return io.ReadAll(io.LimitReader(f, max+1))
}

// MaxDataFork is the largest data fork ResFork loads into memory.
const MaxDataFork = 2 << 30

// IsSidecarName reports whether base is a metadata sidecar name.
func IsSidecarName(base string) bool {
	return base == ".AppleDouble" || (strings.HasPrefix(base, "._") && len(base) > 2)
}

// SidecarCandidates returns the possible sidecar paths for path, in probe order.
func SidecarCandidates(path string) []struct{ Path, Style string } {
	dir, base := filepath.Split(filepath.Clean(path))
	type c = struct{ Path, Style string }
	return []c{
		{filepath.Join(dir, "._"+base), StyleDotUnderscore},
		{filepath.Join(dir, ".AppleDouble", base), StyleAppleDouble},
	}
}

// FindSidecar locates an AppleDouble sidecar for path.
func FindSidecar(path string) (string, string, bool) {
	for _, c := range SidecarCandidates(path) {
		if st, err := os.Lstat(c.Path); err == nil && st.Mode().IsRegular() {
			return c.Path, c.Style, true
		}
	}
	return "", "", false
}

// SidecarPathFor returns the sidecar path for a given style.
func SidecarPathFor(path, style string) string {
	dir, base := filepath.Split(filepath.Clean(path))
	if style == StyleAppleDouble {
		return filepath.Join(dir, ".AppleDouble", base)
	}
	return filepath.Join(dir, "._"+base)
}

func metaFromAD(ad *AppleDouble) Meta {
	var m Meta
	if fi, ok := ad.FinderInfo(); ok {
		m.FinderInfo = fi
		m.HasFinder = true
	}
	if r, ok := ad.Get(IDResourceFork); ok {
		m.ResourceFork = r
		m.HasResource = len(r) > 0
	}
	if n, ok := ad.Get(IDRealName); ok {
		m.RealName = string(n)
	}
	if c, ok := ad.Get(IDComment); ok {
		m.Comment = strings.TrimRight(string(c), "\x00")
		m.HasComment = len(m.Comment) > 0
	}
	if d, ok := ad.Dates(); ok {
		m.Dates = d
		m.HasDates = true
	}
	if d, ok := ad.Get(IDProDOSInfo); ok {
		m.ProDOSRaw = d
		m.ProDOSSource = "sidecar"
		if p, err := DecodeProDOSInfo(d); err == nil {
			// Netatalk reserves an all-zero entry 11 in its v2 sidecars.
			// Treat that placeholder as "no record".
			if p != (ProDOSInfo{}) {
				m.ProDOS = p
				m.HasProDOS = true
			} else {
				m.ProDOSRaw = nil
				m.ProDOSSource = ""
			}
		} else {
			m.ProDOSInvalid = true
		}
	}
	return m
}

// ReadSidecar parses an AppleDouble sidecar file.
func ReadSidecar(path string) (*AppleDouble, error) {
	b, err := ReadFileLimited(path, MaxAppleDoubleSize)
	if err != nil {
		return nil, err
	}
	ad, err := ParseAppleDouble(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if ad.Magic != MagicAppleDouble {
		return nil, fmt.Errorf("%s: %w: expected AppleDouble magic", path, ErrNotAppleDouble)
	}
	return ad, nil
}

// XattrSupported probes whether user xattrs can be read on path.
func XattrSupported(path string) bool {
	_, err := listxattr(path)
	return !errors.Is(err, ErrNoXattrSupport)
}

// ListXattrs lists xattr names on path.
func ListXattrs(path string) ([]string, error) { return listxattr(path) }

// ReadXattrMeta reads Netatalk/vfs_fruit metadata and resource fork xattrs.
// found is true if either xattr exists. A corrupt metadata xattr is an error.
func ReadXattrMeta(path string) (m Meta, found bool, err error) {
	md, ok, err := getxattr(path, XattrMetadata)
	if err != nil {
		return m, false, err
	}
	if ok {
		found = true
		ad, perr := ParseMetadataEA(md)
		if perr != nil {
			return m, true, fmt.Errorf("%s: %s: %w", path, XattrMetadata, perr)
		}
		m = metaFromAD(ad)
		m.ResourceFork = nil
		m.HasResource = false
	}
	rf, ok, err := getxattr(path, XattrResourceFork)
	if err != nil {
		return m, found, err
	}
	if ok {
		found = true
		m.ResourceFork = rf
		m.HasResource = true
	}
	return m, found, nil
}

// RawMetadataXattr returns the raw metadata xattr.
func RawMetadataXattr(path string) ([]byte, bool, error) {
	return getxattr(path, XattrMetadata)
}

// WriteXattrMeta writes metadata to xattrs. The Finder info is written when
// m.HasFinder is true (merged into any existing metadata blob). The resource
// fork xattr is written when m.HasResource is true and non-empty.
func WriteXattrMeta(path string, m Meta) error {
	if m.HasFinder || m.HasComment || m.HasDates {
		existing, _, err := getxattr(path, XattrMetadata)
		if err != nil {
			return err
		}
		blob := existing
		if m.HasFinder {
			blob, err = UpdateMetadataFinderInfo(blob, m.FinderInfo)
			if err != nil {
				// Existing blob is corrupt: replace it.
				blob = NewNetatalkMetadata(m.FinderInfo)
			}
		}
		if m.HasComment {
			if len(m.Comment) > MaxCommentLen {
				return fmt.Errorf("%s: comment is %d bytes (Classic Mac limit is %d bytes)", path, len(m.Comment), MaxCommentLen)
			}
			blob, err = UpdateMetadataComment(blob, m.Comment)
			if err != nil {
				// Existing blob is corrupt: replace it.
				blob, err = UpdateMetadataComment(nil, m.Comment)
				if err != nil {
					return err
				}
			}
		}
		if m.HasDates {
			blob, err = UpdateMetadataDates(blob, m.Dates)
			if err != nil {
				blob, err = UpdateMetadataDates(nil, m.Dates)
				if err != nil {
					return err
				}
			}
		}
		if err := setxattr(path, XattrMetadata, blob); err != nil {
			return fmt.Errorf("%s: set %s: %w", path, XattrMetadata, err)
		}
	}
	if m.HasResource && len(m.ResourceFork) > 0 {
		if err := setxattr(path, XattrResourceFork, m.ResourceFork); err != nil {
			return fmt.Errorf("%s: set %s: %w", path, XattrResourceFork, err)
		}
	}
	return nil
}

// WriteSidecar writes metadata to an AppleDouble sidecar of the given style,
// merging into an existing sidecar when one is present.
func WriteSidecar(path, style string, m Meta) error {
	sp := SidecarPathFor(path, style)
	var ad *AppleDouble
	if b, err := ReadFileLimited(sp, MaxAppleDoubleSize); err == nil {
		if parsed, perr := ParseAppleDouble(b); perr == nil && parsed.Magic == MagicAppleDouble {
			ad = parsed
		}
	}
	if ad == nil {
		// Keep the other style's content if it exists.
		if other, _, ok := FindSidecar(path); ok && other != sp {
			if parsed, perr := ReadSidecar(other); perr == nil {
				ad = parsed
			}
		}
	}
	if ad == nil {
		ad = NewSidecar(FinderInfo{}, nil)
		if !m.HasFinder {
			ad.Remove(IDFinderInfo)
		}
	}
	if m.HasFinder {
		ad.SetFinderInfo(m.FinderInfo)
	}
	if m.HasComment {
		if len(m.Comment) > MaxCommentLen {
			return fmt.Errorf("%s: comment is %d bytes (Classic Mac limit is %d bytes)", path, len(m.Comment), MaxCommentLen)
		}
		if m.Comment == "" {
			ad.Remove(IDComment)
		} else {
			ad.Set(IDComment, []byte(m.Comment))
		}
	}
	if m.HasResource {
		if len(m.ResourceFork) > 0 {
			ad.Set(IDResourceFork, m.ResourceFork)
		}
	}
	if m.HasDates {
		ad.SetDates(m.Dates)
	}
	if m.HasProDOS {
		ad.Set(IDProDOSInfo, m.ProDOS.Encode())
	} else if m.ProDOSInvalid && len(m.ProDOSRaw) > 0 {
		ad.Set(IDProDOSInfo, append([]byte(nil), m.ProDOSRaw...))
	}
	if style == StyleAppleDouble {
		if err := os.MkdirAll(filepath.Dir(sp), 0o755); err != nil {
			return err
		}
	}
	return writeFileAtomic(sp, ad.Encode(), 0o644)
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".resfork-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Chmod(name, mode); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}

// WriteFileAtomic writes data to path via a temporary file and rename.
func WriteFileAtomic(path string, data []byte, mode os.FileMode) error {
	return writeFileAtomic(path, data, mode)
}

// Load reads a live file (not a container) and its metadata. It prefers
// xattrs; if none exist it looks for an AppleDouble sidecar.
func Load(path string) (*Object, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	obj := &Object{Path: path, Name: filepath.Base(path), IsDir: st.IsDir(), Backend: BackendPlain}
	if !st.IsDir() {
		obj.DataSize = st.Size()
	}
	xm, found, xerr := ReadXattrMeta(path)
	if found && xerr != nil {
		return nil, xerr
	}
	if found {
		obj.Meta = xm
		obj.Backend = BackendXattr
		attachProDOS(obj)
		return obj, nil
	}
	if sp, style, ok := FindSidecar(path); ok {
		ad, err := ReadSidecar(sp)
		if err != nil {
			return nil, err
		}
		obj.Meta = metaFromAD(ad)
		obj.Backend = BackendAppleDouble
		obj.SidecarPath = sp
		obj.SidecarStyle = style
	}
	attachProDOS(obj)
	return obj, nil
}

// attachProDOS fills the ProDOS record from the separate xattr or a sidecar
// when the metadata already read did not include it.
func attachProDOS(obj *Object) {
	if obj.Meta.HasProDOS || obj.Meta.ProDOSInvalid {
		return
	}
	rec, err := ReadProDOSRecord(obj.Path)
	if err != nil {
		return
	}
	if rec.Found || rec.Invalid {
		obj.Meta.ProDOS = rec.Info
		obj.Meta.HasProDOS = rec.Found
		obj.Meta.ProDOSInvalid = rec.Invalid
		obj.Meta.ProDOSRaw = rec.Raw
		obj.Meta.ProDOSSource = rec.Source
	}
}

// LoadData reads the data fork too.
func LoadData(obj *Object) error {
	if obj.IsDir {
		return nil
	}
	b, err := ReadFileLimited(obj.Path, MaxDataFork)
	if err != nil {
		return err
	}
	obj.DataFork = b
	return nil
}

// ChooseBackend decides where to write metadata for path. want may be
// "xattr", "appledouble", "dotunderscore" or "" / "auto".
func ChooseBackend(path, want string) (backend, style string, err error) {
	switch want {
	case BackendXattr:
		if !XattrSupported(path) {
			return "", "", fmt.Errorf("%s: %w", path, ErrNoXattrSupport)
		}
		return BackendXattr, "", nil
	case StyleAppleDouble:
		return BackendAppleDouble, StyleAppleDouble, nil
	case StyleDotUnderscore:
		return BackendAppleDouble, StyleDotUnderscore, nil
	case "", "auto":
	default:
		return "", "", fmt.Errorf("unknown backend %q (want xattr, appledouble, dotunderscore, or auto)", want)
	}
	if _, found, err := ReadXattrMeta(path); err == nil && found {
		return BackendXattr, "", nil
	}
	if _, style, ok := FindSidecar(path); ok {
		return BackendAppleDouble, style, nil
	}
	if XattrSupported(path) {
		return BackendXattr, "", nil
	}
	return BackendAppleDouble, StyleDotUnderscore, nil
}

// StoreMeta writes metadata for path using the chosen backend.
func StoreMeta(path, backend, style string, m Meta) error {
	var err error
	if backend == BackendXattr {
		err = WriteXattrMeta(path, m)
	} else {
		err = WriteSidecar(path, style, m)
	}
	if err != nil {
		return err
	}
	if m.HasProDOS {
		return WriteProDOSRecord(path, backend, style, m.ProDOS.Encode())
	}
	if m.ProDOSInvalid && len(m.ProDOSRaw) > 0 {
		// Keep a record with an unexpected length exactly as stored.
		return WriteProDOSRecord(path, backend, style, m.ProDOSRaw)
	}
	return nil
}
