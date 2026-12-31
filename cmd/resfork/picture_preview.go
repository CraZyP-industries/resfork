package main

import (
	"path/filepath"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/fork"
	"github.com/CraZyP-industries/resfork/internal/rsrc"
)

// loadDataForkBytes returns the data fork of a file, decoding MacBinary,
// BinHex, AppleSingle, and AppleDouble containers.
func loadDataForkBytes(path string) ([]byte, error) {
	l, err := loadAny(path)
	if err != nil {
		return nil, err
	}
	if l.file != nil {
		return l.file.DataFork, nil
	}
	if l.obj == nil || l.IsDir {
		return nil, nil
	}
	if l.obj.DataSize > 64<<20 {
		return nil, nil
	}
	if err := fork.LoadData(l.obj); err != nil {
		return nil, err
	}
	return l.obj.DataFork, nil
}

// picturePreviews renders PICT files, 'PICT' resources, and MacPaint files.
func picturePreviews(path, typ string, rf []byte) []rsrc.PictureInfo {
	out := []rsrc.PictureInfo{}
	add := func(kind, source string, id int16, name string, data []byte) {
		img, ver, partial, note, err := rsrc.DecodePICT(data)
		if kind == "MacPaint" {
			img, err = rsrc.DecodeMacPaint(data)
			ver, partial, note = 0, false, ""
		}
		if err != nil {
			if kind == "PICT" || kind == "MacPaint" {
				out = append(out, rsrc.PictureInfo{Kind: kind, Source: source, ID: id, Name: name, Note: "cannot preview: " + err.Error()})
			}
			return
		}
		du, derr := rsrc.PNGDataURL(img)
		if derr != nil {
			return
		}
		b := img.Bounds()
		out = append(out, rsrc.PictureInfo{Kind: kind, Source: source, ID: id, Name: name, Version: ver, Width: b.Dx(), Height: b.Dy(), Partial: partial, Note: note, DataURL: du})
	}

	ext := strings.ToLower(filepath.Ext(path))
	data, err := loadDataForkBytes(path)
	if err == nil && len(data) > 0 {
		switch {
		case typ == "PNTG" || ((ext == ".mac" || ext == ".pntg") && typ != "PICT" && !rsrc.IsPICT(data)):
			add("MacPaint", "data", 0, "", data)
		case rsrc.IsPICT(data):
			src := "data"
			if len(data) >= 522 && rsrc.IsPICT(data[512:]) && !rsrc.IsPICT(data[:512]) {
				src = "data+512"
			}
			add("PICT", src, 0, "", data)
		case typ == "PICT":
			add("PICT", "data", 0, "", data)
		}
	}
	if len(rf) > 0 {
		if f, err := rsrc.Parse(rf); err == nil {
			for _, r := range f.ByType("PICT") {
				if len(out) >= 16 {
					break
				}
				add("PICT", "resource", r.ID, r.Name, r.Data)
			}
		}
	}
	return out
}
