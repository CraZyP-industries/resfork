package hfs

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

// EditOptions controls Classic HFS disk image editing operations.
type EditOptions struct {
	// Backend selects how Mac metadata/resource forks are read from local
	// source files for AddFile / ReplaceFile: "" / "auto", "xattr",
	// "appledouble", "dotunderscore", or "plain".
	Backend string
	// Overwrite allows AddFile to replace an existing file at dstPath.
	Overwrite bool
	// Recursive allows Remove to delete non-empty folders.
	Recursive bool
	// Parents allows Mkdir (and AddFile) to create missing parent folders.
	Parents bool
}

// EditResult summarizes one HFS disk image edit operation.
type EditResult struct {
	Image               string `json:"image"`
	Action              string `json:"action"`
	Path                string `json:"path"`
	VolumeName          string `json:"volume_name"`
	Container           string `json:"container"`
	AllocationBlockSize uint32 `json:"allocation_block_size"`
	AllocationBlocks    uint32 `json:"allocation_blocks"`
	FreeBlocks          uint32 `json:"free_blocks"`
	Files               int    `json:"files"`
	Folders             int    `json:"folders"`
	DataForkSize        int64  `json:"data_fork_size,omitempty"`
	ResourceForkSize    int64  `json:"resource_fork_size,omitempty"`
	Type                string `json:"type,omitempty"`
	Creator             string `json:"creator,omitempty"`
	Removed             int    `json:"removed,omitempty"`
}

// AddFile adds a local file (preserving data fork, resource fork, Finder info,
// Type/Creator, and dates) into an existing Classic HFS disk image at dstPath.
// If dstPath is "" or "/" or names an existing folder inside the image, the
// file is placed inside that folder using the base name of srcPath.
// Writes safely via a temporary file and atomic replace.
func AddFile(imgPath, srcPath, dstPath string, opts EditOptions) (EditResult, error) {
	if srcPath == "" {
		return EditResult{}, errors.New("add needs a source file path")
	}
	backend, err := validateEditBackend(opts.Backend)
	if err != nil {
		return EditResult{}, err
	}
	st, err := os.Stat(srcPath)
	if err != nil {
		return EditResult{}, err
	}
	if st.IsDir() {
		return EditResult{}, fmt.Errorf("%s is a directory, not a regular file", srcPath)
	}
	if !st.Mode().IsRegular() {
		return EditResult{}, fmt.Errorf("%s is not a regular file", srcPath)
	}
	data, err := fork.ReadFileLimited(srcPath, fork.MaxDataFork)
	if err != nil {
		return EditResult{}, err
	}
	meta, err := readMetaForCreate(srcPath, backend)
	if err != nil {
		return EditResult{}, err
	}

	nowMac := timeToMacSec(time.Now().UTC())
	mt := timeToMacSec(st.ModTime().UTC())
	if mt == 0 {
		mt = nowMac
	}
	cr, md, bk := mt, mt, uint32(0)
	if meta.HasDates {
		if meta.Dates.Create != 0 {
			cr = uint32(meta.Dates.Create)
		}
		if meta.Dates.Modify != 0 {
			md = uint32(meta.Dates.Modify)
		}
		if meta.Dates.Backup != 0 {
			bk = uint32(meta.Dates.Backup)
		}
	}
	var fi [32]byte
	if meta.HasFinder {
		fi = meta.FinderInfo.Raw
	}

	var res EditResult
	err = editVolume(imgPath, nowMac, func(ev *editableVolume) error {
		parent, fileName, err := ev.resolveFileTarget(dstPath, filepath.Base(srcPath), opts.Parents, nowMac)
		if err != nil {
			return err
		}
		macName := sanitizeHFSName(fileName, 31)
		if len(macName) == 0 {
			return fmt.Errorf("invalid destination name %q", fileName)
		}
		existing := ev.findChild(parent.cnid, macName)
		action := "added"
		if existing != nil {
			if existing.isDir {
				return fmt.Errorf("%s is a folder in the HFS image", ev.pathOf(existing))
			}
			if !opts.Overwrite {
				return fmt.Errorf("%w: %s already exists in HFS image", fork.ErrExists, ev.pathOf(existing))
			}
			existing.data = data
			existing.rsrc = meta.ResourceFork
			existing.finderInfo = fi
			existing.created = cr
			existing.modified = md
			existing.backup = bk
			action = "replaced"
			res.Path = ev.pathOf(existing)
		} else {
			f := &srcItem{
				isDir:      false,
				cnid:       ev.allocCNID(),
				parentCNID: parent.cnid,
				name:       macName,
				data:       data,
				rsrc:       meta.ResourceFork,
				finderInfo: fi,
				created:    cr,
				modified:   md,
				backup:     bk,
			}
			ev.items = append(ev.items, f)
			res.Path = ev.pathOf(f)
		}
		res.Action = action
		res.DataForkSize = int64(len(data))
		res.ResourceForkSize = int64(len(meta.ResourceFork))
		if meta.HasFinder {
			res.Type = meta.FinderInfo.Type()
			res.Creator = meta.FinderInfo.Creator()
		}
		return nil
	}, &res)
	return res, err
}

// ReplaceFile replaces an existing file at dstPath inside a Classic HFS image
// with srcPath (keeping data fork, resource fork, Finder info, Type/Creator,
// and dates). Returns fs.ErrNotExist if dstPath does not exist.
func ReplaceFile(imgPath, srcPath, dstPath string, opts EditOptions) (EditResult, error) {
	if srcPath == "" {
		return EditResult{}, errors.New("replace needs a source file path")
	}
	if strings.Trim(dstPath, "/") == "" {
		return EditResult{}, errors.New("replace needs a destination file path inside the image")
	}
	backend, err := validateEditBackend(opts.Backend)
	if err != nil {
		return EditResult{}, err
	}
	st, err := os.Stat(srcPath)
	if err != nil {
		return EditResult{}, err
	}
	if st.IsDir() || !st.Mode().IsRegular() {
		return EditResult{}, fmt.Errorf("%s is not a regular file", srcPath)
	}
	data, err := fork.ReadFileLimited(srcPath, fork.MaxDataFork)
	if err != nil {
		return EditResult{}, err
	}
	meta, err := readMetaForCreate(srcPath, backend)
	if err != nil {
		return EditResult{}, err
	}
	nowMac := timeToMacSec(time.Now().UTC())
	mt := timeToMacSec(st.ModTime().UTC())
	if mt == 0 {
		mt = nowMac
	}
	cr, md, bk := mt, mt, uint32(0)
	if meta.HasDates {
		if meta.Dates.Create != 0 {
			cr = uint32(meta.Dates.Create)
		}
		if meta.Dates.Modify != 0 {
			md = uint32(meta.Dates.Modify)
		}
		if meta.Dates.Backup != 0 {
			bk = uint32(meta.Dates.Backup)
		}
	}
	var fi [32]byte
	if meta.HasFinder {
		fi = meta.FinderInfo.Raw
	}

	var res EditResult
	err = editVolume(imgPath, nowMac, func(ev *editableVolume) error {
		target, ok := ev.findPath(dstPath)
		if !ok {
			return fmt.Errorf("%w: %q not found in HFS image", fs.ErrNotExist, dstPath)
		}
		if target.isDir {
			return fmt.Errorf("%s is a folder, not a file", ev.pathOf(target))
		}
		target.data = data
		target.rsrc = meta.ResourceFork
		target.finderInfo = fi
		target.created = cr
		target.modified = md
		target.backup = bk
		res.Action = "replaced"
		res.Path = ev.pathOf(target)
		res.DataForkSize = int64(len(data))
		res.ResourceForkSize = int64(len(meta.ResourceFork))
		if meta.HasFinder {
			res.Type = meta.FinderInfo.Type()
			res.Creator = meta.FinderInfo.Creator()
		}
		return nil
	}, &res)
	return res, err
}

// Remove deletes a file or folder from an existing Classic HFS disk image.
// Removing a non-empty folder requires opts.Recursive = true.
func Remove(imgPath, targetPath string, opts EditOptions) (EditResult, error) {
	if strings.Trim(targetPath, "/") == "" {
		return EditResult{}, errors.New("cannot remove the volume root")
	}
	nowMac := timeToMacSec(time.Now().UTC())
	var res EditResult
	err := editVolume(imgPath, nowMac, func(ev *editableVolume) error {
		target, ok := ev.findPath(targetPath)
		if !ok {
			return fmt.Errorf("%w: %q not found in HFS image", fs.ErrNotExist, targetPath)
		}
		if target.cnid == rootCNID {
			return errors.New("cannot remove the volume root")
		}
		toRemove := map[uint32]bool{target.cnid: true}
		if target.isDir {
			changed := true
			for changed {
				changed = false
				for _, it := range ev.items {
					if !toRemove[it.cnid] && toRemove[it.parentCNID] {
						toRemove[it.cnid] = true
						changed = true
					}
				}
			}
			if len(toRemove) > 1 && !opts.Recursive {
				return fmt.Errorf("folder %q is not empty (use recursive to remove it and its contents)", ev.pathOf(target))
			}
		}
		targetDisplay := ev.pathOf(target)
		kept := make([]*srcItem, 0, len(ev.items)-len(toRemove))
		for _, it := range ev.items {
			if !toRemove[it.cnid] {
				kept = append(kept, it)
			}
		}
		ev.items = kept
		res.Action = "removed"
		res.Path = targetDisplay
		res.Removed = len(toRemove)
		return nil
	}, &res)
	return res, err
}

// Mkdir creates a folder inside an existing Classic HFS disk image.
func Mkdir(imgPath, dirPath string, opts EditOptions) (EditResult, error) {
	comps := splitHFSPath(dirPath)
	if len(comps) == 0 {
		return EditResult{}, errors.New("mkdir needs a folder path inside the image")
	}
	nowMac := timeToMacSec(time.Now().UTC())
	var res EditResult
	err := editVolume(imgPath, nowMac, func(ev *editableVolume) error {
		cur := ev.root
		for i, c := range comps {
			isLast := i == len(comps)-1
			macName := sanitizeHFSName(c, 31)
			if len(macName) == 0 {
				return fmt.Errorf("invalid folder name %q", c)
			}
			child := ev.findChild(cur.cnid, macName)
			if child != nil {
				if !child.isDir {
					return fmt.Errorf("%s exists and is a file", ev.pathOf(child))
				}
				if isLast && !opts.Parents {
					return fmt.Errorf("%w: folder %s already exists in HFS image", fork.ErrExists, ev.pathOf(child))
				}
				cur = child
				continue
			}
			if !isLast && !opts.Parents {
				return fmt.Errorf("%w: parent folder %q not found in HFS image", fs.ErrNotExist, strings.Join(comps[:i+1], "/"))
			}
			d := &srcItem{
				isDir:      true,
				cnid:       ev.allocCNID(),
				parentCNID: cur.cnid,
				name:       macName,
				created:    nowMac,
				modified:   nowMac,
			}
			ev.items = append(ev.items, d)
			cur = d
		}
		res.Action = "mkdir"
		res.Path = ev.pathOf(cur)
		return nil
	}, &res)
	return res, err
}

func validateEditBackend(b string) (string, error) {
	backend := strings.ToLower(strings.TrimSpace(b))
	switch backend {
	case "", "auto", fork.BackendXattr, fork.StyleAppleDouble, fork.StyleDotUnderscore, fork.BackendPlain:
		return backend, nil
	default:
		return "", fmt.Errorf("unknown backend %q (want auto, xattr, appledouble, dotunderscore, or plain)", b)
	}
}

func splitHFSPath(p string) []string {
	clean := strings.Trim(strings.TrimSpace(p), "/")
	if clean == "" {
		return nil
	}
	parts := strings.Split(clean, "/")
	out := make([]string, 0, len(parts))
	for _, s := range parts {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

type editableVolume struct {
	root     *srcItem
	items    []*srcItem
	nextCNID uint32
}

func (ev *editableVolume) allocCNID() uint32 {
	id := ev.nextCNID
	ev.nextCNID++
	return id
}

func (ev *editableVolume) findChild(parentCNID uint32, macName []byte) *srcItem {
	want := foldedKey(macName)
	for _, it := range ev.items {
		if it.cnid != rootCNID && it.parentCNID == parentCNID && foldedKey(it.name) == want {
			return it
		}
	}
	return nil
}

func (ev *editableVolume) findPath(p string) (*srcItem, bool) {
	comps := splitHFSPath(p)
	if len(comps) == 0 {
		return ev.root, true
	}
	cur := ev.root
	for _, c := range comps {
		if !cur.isDir {
			return nil, false
		}
		child := ev.findChild(cur.cnid, EncodeMacRoman(c))
		if child == nil {
			child = ev.findChild(cur.cnid, sanitizeHFSName(c, 31))
		}
		if child == nil {
			return nil, false
		}
		cur = child
	}
	return cur, true
}

func (ev *editableVolume) pathOf(target *srcItem) string {
	if target == nil || target.cnid == rootCNID {
		return ""
	}
	byCNID := make(map[uint32]*srcItem, len(ev.items))
	for _, it := range ev.items {
		byCNID[it.cnid] = it
	}
	var parts []string
	cur := target
	for depth := 0; cur != nil && cur.cnid != rootCNID && depth < 128; depth++ {
		parts = append(parts, DecodeMacRoman(cur.name))
		cur = byCNID[cur.parentCNID]
	}
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	return strings.Join(parts, "/")
}

func (ev *editableVolume) resolveFileTarget(dstPath, baseName string, makeParents bool, nowMac uint32) (*srcItem, string, error) {
	trimmed := strings.TrimSpace(dstPath)
	trailingSlash := strings.HasSuffix(trimmed, "/")
	comps := splitHFSPath(trimmed)
	if len(comps) == 0 {
		return ev.root, baseName, nil
	}
	if existing, ok := ev.findPath(trimmed); ok && existing.isDir {
		return existing, baseName, nil
	}
	if trailingSlash {
		cur := ev.root
		for i, c := range comps {
			macName := sanitizeHFSName(c, 31)
			child := ev.findChild(cur.cnid, macName)
			if child == nil {
				if !makeParents {
					return nil, "", fmt.Errorf("%w: folder %q not found in HFS image", fs.ErrNotExist, strings.Join(comps[:i+1], "/"))
				}
				d := &srcItem{
					isDir:      true,
					cnid:       ev.allocCNID(),
					parentCNID: cur.cnid,
					name:       macName,
					created:    nowMac,
					modified:   nowMac,
				}
				ev.items = append(ev.items, d)
				cur = d
				continue
			}
			if !child.isDir {
				return nil, "", fmt.Errorf("%s is a file, not a folder", ev.pathOf(child))
			}
			cur = child
		}
		return cur, baseName, nil
	}
	cur := ev.root
	for i := 0; i < len(comps)-1; i++ {
		c := comps[i]
		macName := sanitizeHFSName(c, 31)
		child := ev.findChild(cur.cnid, macName)
		if child == nil {
			if !makeParents {
				return nil, "", fmt.Errorf("%w: parent folder %q not found in HFS image", fs.ErrNotExist, strings.Join(comps[:i+1], "/"))
			}
			d := &srcItem{
				isDir:      true,
				cnid:       ev.allocCNID(),
				parentCNID: cur.cnid,
				name:       macName,
				created:    nowMac,
				modified:   nowMac,
			}
			ev.items = append(ev.items, d)
			cur = d
			continue
		}
		if !child.isDir {
			return nil, "", fmt.Errorf("%s is a file, not a folder", ev.pathOf(child))
		}
		cur = child
	}
	return cur, comps[len(comps)-1], nil
}

func editVolume(imgPath string, nowMac uint32, mutate func(*editableVolume) error, res *EditResult) error {
	if imgPath == "" {
		return errors.New("image path is required")
	}
	st, err := os.Stat(imgPath)
	if err != nil {
		return err
	}
	perm := st.Mode().Perm()
	if perm == 0 {
		perm = 0o644
	}

	v, err := Open(imgPath)
	if err != nil {
		return err
	}
	defer v.Close()

	if v.fsType != FilesystemHFS {
		return fmt.Errorf("editing %s (%s) images is not supported; only Classic HFS raw, Disk Copy 4.2, and APM images can be edited", v.fsType, v.container)
	}
	switch v.container {
	case ContainerRaw, ContainerDiskCopy, ContainerAPM:
	default:
		return fmt.Errorf("editing %s container images is not supported; only Classic HFS raw, Disk Copy 4.2, and APM images can be edited", v.container)
	}

	origBytes, err := fork.ReadFileLimited(imgPath, fork.MaxDataFork)
	if err != nil {
		return err
	}
	if v.partStart < 0 || v.partSize <= mdbOffset+sectorSize || v.partStart+v.partSize > int64(len(origBytes)) {
		return fmt.Errorf("invalid HFS partition bounds (%d..%d in %d-byte image)", v.partStart, v.partStart+v.partSize, len(origBytes))
	}
	rawVol := origBytes[v.partStart : v.partStart+v.partSize]
	origMDB := rawVol[mdbOffset : mdbOffset+sectorSize]

	volNameLen := int(origMDB[36])
	if volNameLen > 27 {
		volNameLen = 27
	}
	volNameMac := append([]byte(nil), origMDB[37:37+volNameLen]...)
	if len(volNameMac) == 0 {
		volNameMac = sanitizeHFSName(v.name, 27)
	}
	volCreated := binary.BigEndian.Uint32(origMDB[2:6])
	if volCreated == 0 {
		volCreated = nowMac
	}
	volAttrs := binary.BigEndian.Uint16(origMDB[10:12]) | 0x0100
	volWrCnt := binary.BigEndian.Uint32(origMDB[70:74]) + 1
	nextCNID := binary.BigEndian.Uint32(origMDB[30:34])
	if nextCNID < 16 {
		nextCNID = 16
	}
	bootBlocks := append([]byte(nil), rawVol[:mdbOffset]...)
	// drFndrInfo[0]: blessed System Folder CNID, kept across edits.
	origBlessed := binary.BigEndian.Uint32(origMDB[92:96])

	root := &srcItem{
		isDir:      true,
		cnid:       rootCNID,
		parentCNID: 1,
		name:       volNameMac,
		created:    volCreated,
		modified:   nowMac,
	}
	items := []*srcItem{root}
	for _, e := range v.List() {
		if e.CNID >= nextCNID {
			nextCNID = e.CNID + 1
		}
		nameBytes := e.rawName
		if len(nameBytes) == 0 {
			nameBytes = EncodeMacRoman(e.Name)
		}
		it := &srcItem{
			isDir:      e.IsDir,
			cnid:       e.CNID,
			parentCNID: e.ParentCNID,
			name:       append([]byte(nil), nameBytes...),
			finderInfo: e.FinderInfo,
			created:    timeToMacSec(e.Created),
			modified:   timeToMacSec(e.Modified),
			backup:     timeToMacSec(e.Backup),
		}
		if !e.IsDir {
			data, derr := v.ReadFork(e, false)
			if derr != nil {
				return fmt.Errorf("read data fork of %q: %w", e.Path, derr)
			}
			rsrc, rerr := v.ReadFork(e, true)
			if rerr != nil {
				return fmt.Errorf("read resource fork of %q: %w", e.Path, rerr)
			}
			it.data = data
			it.rsrc = rsrc
		}
		items = append(items, it)
	}

	ev := &editableVolume{
		root:     root,
		items:    items,
		nextCNID: nextCNID,
	}
	if err := mutate(ev); err != nil {
		return err
	}

	byCNID := make(map[uint32]*srcItem, len(ev.items))
	for _, it := range ev.items {
		it.valence = 0
		byCNID[it.cnid] = it
	}
	var rootFiles, rootDirs, totalFiles, totalDirs int
	for _, it := range ev.items {
		if it.cnid == rootCNID {
			continue
		}
		if p, ok := byCNID[it.parentCNID]; ok {
			p.valence++
		}
		if it.isDir {
			totalDirs++
			if it.parentCNID == rootCNID {
				rootDirs++
			}
		} else {
			totalFiles++
			if it.parentCNID == rootCNID {
				rootFiles++
			}
		}
	}

	// Keep the blessed folder unless the edit removed it.
	var blessedCNID uint32
	if origBlessed != 0 {
		for _, it := range ev.items {
			if it.isDir && it.cnid == origBlessed {
				blessedCNID = origBlessed
				break
			}
		}
	}
	rebuiltVol, cres, err := buildClassicHFS(
		ev.items, volNameMac, ev.nextCNID,
		rootFiles, rootDirs, totalFiles, totalDirs,
		v.partSize, nowMac, blessedCNID, findTBXIInFolder(ev.items, blessedCNID), false,
	)
	if err != nil {
		return err
	}
	copy(rebuiltVol[:mdbOffset], bootBlocks)
	mdb := rebuiltVol[mdbOffset : mdbOffset+sectorSize]
	put32(mdb[2:6], volCreated)
	put16(mdb[10:12], volAttrs)
	put32(mdb[70:74], volWrCnt)
	altOff := int64(len(rebuiltVol)) - 2*sectorSize
	if altOff >= mdbOffset+sectorSize {
		copy(rebuiltVol[altOff:altOff+sectorSize], mdb)
	}

	var outBytes []byte
	switch v.container {
	case ContainerRaw:
		outBytes = rebuiltVol
	case ContainerDiskCopy:
		outBytes = wrapDC42(volNameMac, rebuiltVol)
		if len(origBytes) >= 84 {
			outBytes[80] = origBytes[80]
			outBytes[81] = origBytes[81]
		}
	case ContainerAPM:
		outBytes = append([]byte(nil), origBytes...)
		copy(outBytes[v.partStart:v.partStart+v.partSize], rebuiltVol)
	}

	verifyVol, err := OpenReader(bytes.NewReader(outBytes), int64(len(outBytes)))
	if err != nil {
		return fmt.Errorf("internal verification of edited image failed: %w", err)
	}
	verifyVol.Close()

	v.Close()

	if err := fork.WriteFileAtomic(imgPath, outBytes, perm); err != nil {
		return err
	}

	res.Image = imgPath
	res.VolumeName = cres.VolumeName
	res.Container = v.container
	res.AllocationBlockSize = cres.AllocationBlockSize
	res.AllocationBlocks = cres.AllocationBlocks
	res.FreeBlocks = cres.FreeBlocks
	res.Files = cres.Files
	res.Folders = cres.Folders
	return nil
}
