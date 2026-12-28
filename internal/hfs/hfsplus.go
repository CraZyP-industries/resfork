package hfs

import (
	"errors"
	"fmt"
	"sort"
	"unicode/utf16"
)

const (
	hfspRecFolder       = 0x0001
	hfspRecFile         = 0x0002
	hfspRecFolderThread = 0x0003
	hfspRecFileThread   = 0x0004
)

func parseHFSPlusExtents(b []byte) []extent {
	out := make([]extent, 0, 8)
	for i := 0; i < 8; i++ {
		e := extent{start: be32(b[i*8 : i*8+4]), count: be32(b[i*8+4 : i*8+8])}
		if e.count > 0 {
			out = append(out, e)
		}
	}
	return out
}

func parseHFSPlusFork(b []byte) (logical int64, totalBlocks uint32, exts []extent) {
	logical = int64(be64(b[0:8]))
	totalBlocks = be32(b[12:16])
	exts = parseHFSPlusExtents(b[16:80])
	return logical, totalBlocks, exts
}

func decodeUTF16BE(b []byte) string {
	n := len(b) / 2
	u := make([]uint16, n)
	for i := 0; i < n; i++ {
		u[i] = be16(b[i*2 : i*2+2])
	}
	return string(utf16.Decode(u))
}

func (v *Volume) readHFSPlusHeader(hdr []byte) error {
	if len(hdr) < 352 {
		return errors.New("HFS+ volume header is truncated")
	}
	sig := be16(hdr[0:2])
	switch sig {
	case sigHFSP:
		v.fsType = FilesystemHFSPlus
	case sigHFSX:
		v.fsType = FilesystemHFSX
	default:
		return fmt.Errorf("%w: unexpected HFS+ signature 0x%04x", ErrNotHFS, sig)
	}
	v.isHFSPlus = true
	v.attributes = be32(hdr[4:8])
	v.created = hfsTime(be32(hdr[16:20]))
	v.modified = hfsTime(be32(hdr[20:24]))
	v.fileCount = be32(hdr[32:36])
	v.dirCount = be32(hdr[36:40])
	v.allocSize = be32(hdr[40:44])
	v.numAlloc = be32(hdr[44:48])
	v.freeAlloc = be32(hdr[48:52])

	if v.allocSize < sectorSize || v.allocSize > 1<<30 || v.allocSize&(v.allocSize-1) != 0 {
		return fmt.Errorf("corrupt HFS+ block size %d", v.allocSize)
	}
	if v.numAlloc == 0 {
		return errors.New("corrupt HFS+ volume: totalBlocks is 0")
	}

	extLogical, _, extExts := parseHFSPlusFork(hdr[192:272])
	catLogical, _, catExts := parseHFSPlusFork(hdr[272:352])
	if extLogical < 0 || extLogical > maxForkBytes {
		return fmt.Errorf("corrupt HFS+ extents file size %d", extLogical)
	}
	if catLogical <= 0 || catLogical > maxForkBytes {
		return fmt.Errorf("corrupt HFS+ catalog file size %d", catLogical)
	}
	v.extSize = extLogical
	v.extExtents = extExts
	v.catSize = catLogical
	v.catExtents = catExts
	return nil
}

func (v *Volume) overflowExtentsHFSPlus(cnid uint32, forkType byte, fabn uint32) ([]extent, error) {
	if v.extents == nil {
		return nil, errors.New("file needs the HFS+ extents overflow file, but it is missing")
	}
	type rec struct {
		fabn uint32
		ext  []extent
	}
	var found []rec
	err := v.extents.leaves(func(key, data []byte) error {
		// HFSPlusExtentKey: keyLen(2) forkType(1) pad(1) fileID(4) startBlock(4) = 12 bytes
		if len(key) < 12 {
			return nil
		}
		if key[2] != forkType || be32(key[4:8]) != cnid {
			return nil
		}
		if len(data) < 64 {
			return fmt.Errorf("HFS+ extents overflow record for file %d is short", cnid)
		}
		found = append(found, rec{fabn: be32(key[8:12]), ext: parseHFSPlusExtents(data[:64])})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(found, func(i, j int) bool { return found[i].fabn < found[j].fabn })
	var out []extent
	next := fabn
	for _, r := range found {
		if r.fabn < next {
			continue
		}
		if r.fabn != next {
			return nil, fmt.Errorf("HFS+ extents overflow for file %d is missing block %d", cnid, next)
		}
		for _, e := range r.ext {
			if e.count == 0 {
				continue
			}
			out = append(out, e)
			next += e.count
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no HFS+ extents overflow records for file %d fork 0x%02x", cnid, forkType)
	}
	return out, nil
}

func (v *Volume) loadCatalogHFSPlus() error {
	var items []catItem
	dirs := map[uint32]catItem{}
	err := v.catalog.leaves(func(key, data []byte) error {
		// HFSPlusCatalogKey: keyLen(2) parentID(4) nameLen(2) utf16be[nameLen*2]
		if len(key) < 8 {
			return nil
		}
		parent := be32(key[2:6])
		nl := int(be16(key[6:8]))
		if 8+nl*2 > len(key) {
			return fmt.Errorf("HFS+ catalog key has bad name length %d", nl)
		}
		name := decodeUTF16BE(key[8 : 8+nl*2])
		if len(data) < 2 {
			return nil
		}
		recType := be16(data[0:2])
		switch recType {
		case hfspRecFolderThread:
			if v.name == "" && parent == rootCNID && len(data) >= 10 {
				tnl := int(be16(data[8:10]))
				if 10+tnl*2 <= len(data) {
					v.name = decodeUTF16BE(data[10 : 10+tnl*2])
				}
			}
			return nil
		case hfspRecFileThread:
			return nil
		case hfspRecFolder:
			if len(data) < 88 {
				return fmt.Errorf("HFS+ folder record %q is short (%d bytes)", name, len(data))
			}
			cnid := be32(data[8:12])
			if cnid == rootCNID && parent == 1 {
				v.name = name
			}
			e := Entry{
				Name:       name,
				IsDir:      true,
				CNID:       cnid,
				ParentCNID: parent,
				Flags:      be16(data[2:4]),
				Created:    hfsTime(be32(data[12:16])),
				Modified:   hfsTime(be32(data[16:20])),
				Backup:     hfsTime(be32(data[24:28])),
			}
			copy(e.FinderInfo[0:16], data[48:64])
			copy(e.FinderInfo[16:32], data[64:80])
			dirs[e.CNID] = catItem{parent: parent, name: name, entry: e}
			items = append(items, catItem{parent: parent, name: name, entry: e})
		case hfspRecFile:
			if len(data) < 248 {
				return fmt.Errorf("HFS+ file record %q is short (%d bytes)", name, len(data))
			}
			dataLogical, dataBlks, dataExts := parseHFSPlusFork(data[88:168])
			rsrcLogical, rsrcBlks, rsrcExts := parseHFSPlusFork(data[168:248])
			e := Entry{
				Name:       name,
				CNID:       be32(data[8:12]),
				ParentCNID: parent,
				Type:       string(data[48:52]),
				Creator:    string(data[52:56]),
				Flags:      be16(data[56:58]),
				DataSize:   dataLogical,
				dataPhys:   int64(dataBlks) * int64(v.allocSize),
				RsrcSize:   rsrcLogical,
				rsrcPhys:   int64(rsrcBlks) * int64(v.allocSize),
				Created:    hfsTime(be32(data[12:16])),
				Modified:   hfsTime(be32(data[16:20])),
				Backup:     hfsTime(be32(data[24:28])),
				dataExt:    dataExts,
				rsrcExt:    rsrcExts,
			}
			copy(e.FinderInfo[0:16], data[48:64])
			copy(e.FinderInfo[16:32], data[64:80])
			items = append(items, catItem{parent: parent, name: name, entry: e})
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("HFS+ catalog: %w", err)
	}
	return v.finalizeCatalog(items, dirs)
}
