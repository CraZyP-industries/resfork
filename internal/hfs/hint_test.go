package hfs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

func TestIsDiskImage(t *testing.T) {
	raw := paddedClassic(t)
	ndifData, ndifRsrc := buildKenCodeNDIF(t, raw)
	dmg := buildUDIF(t, raw, udifChunkLZFSE, 0, mustB64(t, fixture_classic_lzfse))
	dir := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ndif := write("Installer.data", ndifData)
	if err := fork.WriteSidecar(ndif, fork.StyleDotUnderscore, fork.Meta{ResourceFork: ndifRsrc, HasResource: true}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		path string
		want bool
	}{
		{write("volume.dmg", dmg), true},
		{write("blob1", dmg), true},
		{write("blob2", raw), true},
		{ndif, true},
		{write("download", wrapContainer(t, "binhex", ndifData, ndifRsrc)), true},
		{write("download2", wrapContainer(t, "macbinary", dmg, nil)), true},
		{write("download3", wrapContainer(t, "applesingle", raw, nil)), true},
		{write("readme", []byte("just some text that is not an image at all")), false},
		{write("doc", wrapContainer(t, "macbinary", []byte("hello"), []byte("rsrc"))), false},
		{dir, false},
	}
	for _, c := range cases {
		if got := IsDiskImage(c.path); got != c.want {
			t.Errorf("IsDiskImage(%s) = %v, want %v", filepath.Base(c.path), got, c.want)
		}
	}
}
