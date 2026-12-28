//go:build !linux

package archive

func setMetadataXattr(path string, blob []byte) error { return nil }

func removeMetadataXattrs(path string) error { return nil }
