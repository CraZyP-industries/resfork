//go:build !linux

package hfs

// writeXattrDates is a no-op off Linux, where Netatalk xattrs are not used.
func writeXattrDates(path string, blob []byte) error { return nil }
