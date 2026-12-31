package fork

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateMetadataComment(t *testing.T) {
	var fi FinderInfo
	_ = fi.SetType("TEXT")
	_ = fi.SetCreator("ttxt")
	fi.SetFlags(0x2000)

	base := NewNetatalkMetadata(fi)
	updated, err := UpdateMetadataComment(base, "Classic Mac comment")
	if err != nil {
		t.Fatalf("UpdateMetadataComment: %v", err)
	}
	if len(updated) != NetatalkEASize {
		t.Fatalf("len = %d, want %d", len(updated), NetatalkEASize)
	}
	ad, err := ParseMetadataEA(updated)
	if err != nil {
		t.Fatalf("ParseMetadataEA: %v", err)
	}
	m := metaFromAD(ad)
	if m.Comment != "Classic Mac comment" || !m.HasComment {
		t.Fatalf("comment = %q (has=%v)", m.Comment, m.HasComment)
	}
	if m.FinderInfo.Type() != "TEXT" || m.FinderInfo.Creator() != "ttxt" || m.FinderInfo.Flags() != 0x2000 {
		t.Fatalf("FinderInfo clobbered: %s/%s 0x%04x", m.FinderInfo.Type(), m.FinderInfo.Creator(), m.FinderInfo.Flags())
	}

	// Clear comment.
	cleared, err := UpdateMetadataComment(updated, "")
	if err != nil {
		t.Fatalf("clear comment: %v", err)
	}
	ad2, err := ParseMetadataEA(cleared)
	if err != nil {
		t.Fatal(err)
	}
	if m2 := metaFromAD(ad2); m2.Comment != "" || m2.FinderInfo.Type() != "TEXT" {
		t.Fatalf("after clear: comment=%q type=%q", m2.Comment, m2.FinderInfo.Type())
	}

	// Too long (> 200 bytes) fails.
	if _, err := UpdateMetadataComment(base, strings.Repeat("a", MaxCommentLen+1)); err == nil {
		t.Fatalf("expected error for >200 byte comment")
	}
}

func TestStoreAndLoadComment(t *testing.T) {
	for _, be := range []string{"dotunderscore", "appledouble", "xattr"} {
		t.Run(be, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "note.txt")
			if err := os.WriteFile(p, []byte("hello"), 0o644); err != nil {
				t.Fatal(err)
			}
			if be == "xattr" && !XattrSupported(p) {
				t.Skip("xattr not supported")
			}
			backend, style, err := ChooseBackend(p, be)
			if err != nil {
				t.Fatal(err)
			}
			var fi FinderInfo
			_ = fi.SetType("TEXT")
			_ = fi.SetCreator("ttxt")
			if err := StoreMeta(p, backend, style, Meta{FinderInfo: fi, HasFinder: true}); err != nil {
				t.Fatal(err)
			}
			if err := StoreMeta(p, backend, style, Meta{Comment: "My Get Info note", HasComment: true}); err != nil {
				t.Fatal(err)
			}
			obj, err := Load(p)
			if err != nil {
				t.Fatal(err)
			}
			if obj.Meta.Comment != "My Get Info note" {
				t.Fatalf("loaded comment = %q", obj.Meta.Comment)
			}
			if obj.Meta.FinderInfo.Type() != "TEXT" {
				t.Fatalf("FinderInfo lost after setting comment: %q", obj.Meta.FinderInfo.Type())
			}
			// Clear comment.
			if err := StoreMeta(p, backend, style, Meta{Comment: "", HasComment: true}); err != nil {
				t.Fatal(err)
			}
			obj2, err := Load(p)
			if err != nil {
				t.Fatal(err)
			}
			if obj2.Meta.Comment != "" {
				t.Fatalf("comment not cleared: %q", obj2.Meta.Comment)
			}
		})
	}
}
