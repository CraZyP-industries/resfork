package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/CraZyP-industries/resfork/internal/archive"
	"github.com/CraZyP-industries/resfork/internal/fork"
	"github.com/CraZyP-industries/resfork/internal/typecreator"
)

// event is one entry in the daemon's recent-activity ring buffer.
type event struct {
	Time   time.Time `json:"time"`
	Action string    `json:"action"`
	Path   string    `json:"path"`
	Detail string    `json:"detail,omitempty"`
	Level  string    `json:"level"`
}

type eventLog struct {
	mu     sync.Mutex
	buf    []event
	max    int
	next   int
	full   bool
	logger *slog.Logger
}

func newEventLog(max int, logger *slog.Logger) *eventLog {
	return &eventLog{max: max, buf: make([]event, max), logger: logger}
}

func (l *eventLog) add(level, action, path, detail string) {
	ev := event{Time: time.Now(), Action: action, Path: path, Detail: detail, Level: level}
	l.mu.Lock()
	l.buf[l.next] = ev
	l.next = (l.next + 1) % l.max
	if l.next == 0 {
		l.full = true
	}
	l.mu.Unlock()
	if l.logger != nil {
		attrs := []any{"action", action, "path", path}
		if detail != "" {
			attrs = append(attrs, "detail", detail)
		}
		switch level {
		case "error":
			l.logger.Error("resfork", attrs...)
		case "warn":
			l.logger.Warn("resfork", attrs...)
		default:
			l.logger.Info("resfork", attrs...)
		}
	}
}

// list returns events newest first.
func (l *eventLog) list() []event {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []event{}
	if l.full {
		for i := 0; i < l.max; i++ {
			out = append(out, l.buf[(l.next+i)%l.max])
		}
	} else {
		out = append(out, l.buf[:l.next]...)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

type fileState struct {
	size    int64
	mod     int64
	stable  int
	doneSig string
}

// watcher polls a directory and unpacks stable container files.
type watcher struct {
	cfg     serverConfig
	events  *eventLog
	detMu   sync.RWMutex
	det     *typecreator.Detector
	mu      sync.Mutex // serializes file operations with API writes
	states  map[string]*fileState
	scans   int
	lastRun time.Time
	opMu    *sync.Mutex
}

func newWatcher(cfg serverConfig, events *eventLog, opMu *sync.Mutex) (*watcher, error) {
	det := typecreator.New()
	if cfg.Rules != "" {
		cr, err := typecreator.LoadRules(cfg.Rules)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		det.AddCustom(cr)
	}
	return &watcher{cfg: cfg, events: events, det: det, states: map[string]*fileState{}, opMu: opMu}, nil
}

func (w *watcher) setDetector(det *typecreator.Detector) {
	w.detMu.Lock()
	w.det = det
	w.detMu.Unlock()
}

func (w *watcher) detector() *typecreator.Detector {
	w.detMu.RLock()
	defer w.detMu.RUnlock()
	return w.det
}

func (w *watcher) run(ctx context.Context) {
	if w.cfg.Watch == "" || w.cfg.ReadOnly {
		return
	}
	w.scan()
	t := time.NewTicker(w.cfg.PollInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.scan()
		}
	}
}

func isContainerName(base string) bool {
	lower := strings.ToLower(base)
	for _, ext := range []string{".bin", ".hqx", ".as", ".sit", ".sitx", ".sea", ".cpt"} {
		if strings.HasSuffix(lower, ext) && len(base) > len(ext) {
			return true
		}
	}
	return false
}

func isSidecarPath(path string) bool {
	base := filepath.Base(path)
	if strings.HasPrefix(base, "._") && len(base) > 2 {
		return true
	}
	if filepath.Base(filepath.Dir(path)) == ".AppleDouble" && base != ".Parent" {
		return true
	}
	return false
}

func sidecarTarget(path string) string {
	base := filepath.Base(path)
	dir := filepath.Dir(path)
	if filepath.Base(dir) == ".AppleDouble" {
		return filepath.Join(filepath.Dir(dir), base)
	}
	return filepath.Join(dir, strings.TrimPrefix(base, "._"))
}

func sig(size, mod int64) string { return fmt.Sprintf("%d:%d", size, mod) }

// scan walks the watch directory once.
func (w *watcher) scan() {
	w.mu.Lock()
	w.scans++
	w.lastRun = time.Now()
	w.mu.Unlock()
	seen := map[string]bool{}
	root := w.cfg.Watch
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		base := d.Name()
		if strings.HasPrefix(base, ".resfork-") || base == ".DS_Store" || strings.HasSuffix(base, ".part") || strings.HasSuffix(base, ".partial") || strings.HasSuffix(base, ".tmp") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		seen[path] = true
		w.consider(path, info)
		return nil
	})
	w.mu.Lock()
	for p := range w.states {
		if !seen[p] {
			delete(w.states, p)
		}
	}
	w.mu.Unlock()
}

func (w *watcher) consider(path string, info os.FileInfo) {
	size, mod := info.Size(), info.ModTime().UnixNano()
	w.mu.Lock()
	st := w.states[path]
	if st == nil {
		st = &fileState{size: size, mod: mod}
		w.states[path] = st
		w.mu.Unlock()
		return // first sighting: wait for the next poll
	}
	if st.size != size || st.mod != mod {
		st.size, st.mod, st.stable = size, mod, 0
		w.mu.Unlock()
		return
	}
	st.stable++
	done := st.doneSig == sig(size, mod)
	w.mu.Unlock()
	if done {
		return
	}
	// Mark done before processing; if processing rewrites this file,
	// markDone records the new size/mtime so it is not seen as a new arrival.
	w.mu.Lock()
	st.doneSig = sig(size, mod)
	w.mu.Unlock()
	w.opMu.Lock()
	w.process(path)
	w.opMu.Unlock()
}

func (w *watcher) markDone(path string) {
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	w.mu.Lock()
	st := w.states[path]
	if st == nil {
		st = &fileState{}
		w.states[path] = st
	}
	st.size, st.mod = info.Size(), info.ModTime().UnixNano()
	st.doneSig = sig(st.size, st.mod)
	w.mu.Unlock()
}

func (w *watcher) process(path string) {
	switch {
	case isSidecarPath(path):
		w.processSidecar(path)
	case w.isArchive(path):
		w.processArchive(path)
	case isContainerName(path) || w.contentIsContainer(path):
		w.processContainer(path)
	default:
		if w.cfg.AutoFixTC {
			w.fixTC(path)
		}
	}
}

// isArchive reports whether path is a StuffIt or Compact Pro archive.
func (w *watcher) isArchive(path string) bool {
	if strings.HasPrefix(filepath.Base(path), ".") {
		return false
	}
	_, ok := archive.Detect(path)
	return ok
}

// processArchive unpacks a .sit/.sitx/.sea/.cpt archive next to itself.
// If any top-level output already exists the archive is left alone, which
// also stops re-unpacking on later scans (loop prevention).
func (w *watcher) processArchive(path string) {
	dir := filepath.Dir(path)
	archiveUnar = w.cfg.Unar
	preview, err := unpackArchive(path, "", dir, w.cfg.Backend, sidecarStyleFor(w.cfg.Backend), true, true, io.Discard, true)
	if err != nil {
		w.events.add("error", "unpack", path, err.Error())
		return
	}
	tops := map[string]bool{}
	for _, e := range preview.Entries {
		top := e.Path
		if i := strings.IndexByte(top, '/'); i >= 0 {
			top = top[:i]
		}
		tops[top] = true
	}
	for top := range tops {
		if _, err := os.Lstat(filepath.Join(dir, top)); err == nil {
			w.events.add("info", "skip", path, "output "+top+" already exists")
			return
		}
	}
	res, err := unpackArchive(path, preview.Format, dir, w.cfg.Backend, sidecarStyleFor(w.cfg.Backend), false, false, io.Discard, true)
	if err != nil {
		w.events.add("error", "unpack", path, err.Error())
		return
	}
	w.events.add("info", "unpack", path, fmt.Sprintf("-> %s (%s, %d file(s), %d folder(s))", dir, res.Format, res.Files, res.Folders))
	if w.cfg.AutoFixTC {
		for _, e := range res.Entries {
			if e.IsDir {
				continue
			}
			w.fixTC(e.Output)
			w.markDone(e.Output)
			w.markSidecarsDone(e.Output)
		}
	}
	for _, e := range res.Entries {
		// Remember plain outputs so they are not re-examined as arrivals,
		// but leave nested archives eligible for unpacking.
		if _, ok := archive.Detect(e.Output); !ok && !isContainerName(e.Output) {
			w.markDone(e.Output)
		}
	}
}

func (w *watcher) contentIsContainer(path string) bool {
	base := filepath.Base(path)
	if strings.HasPrefix(base, ".") {
		return false
	}
	head, err := readHead(path, 8192)
	if err != nil {
		return false
	}
	k := containerKind(path, head)
	return k == "binhex" || k == "applesingle" || k == "macbinary"
}

func (w *watcher) processContainer(path string) {
	f, name, err := decodeContainer(path)
	if err != nil {
		// Not a real container (for example a plain .bin disk image): leave it,
		// but still offer Type/Creator fixing.
		if w.cfg.AutoFixTC && !isContainerName(path) {
			w.fixTC(path)
			return
		}
		if isContainerName(path) {
			w.events.add("warn", "skip", path, "not a decodable container: "+err.Error())
		}
		return
	}
	_ = f
	dst := filepath.Join(filepath.Dir(path), name)
	if _, err := os.Lstat(dst); err == nil {
		w.events.add("info", "skip", path, "output "+filepath.Base(dst)+" already exists")
		return
	}
	res, err := unpackOne(path, "", w.cfg.Backend, sidecarStyleFor(w.cfg.Backend), false, false, io.Discard, true)
	if err != nil {
		w.events.add("error", "unpack", path, err.Error())
		return
	}
	w.events.add("info", "unpack", path, fmt.Sprintf("-> %s (%s, %s/%s) [%s]", filepath.Base(res.Output), res.Format, res.Type, res.Creator, res.Backend))
	w.markDone(res.Output)
	if w.cfg.AutoFixTC {
		w.fixTC(res.Output)
		w.markDone(res.Output)
	}
}

func sidecarStyleFor(backend string) string {
	if backend == "appledouble" {
		return fork.StyleAppleDouble
	}
	return fork.StyleDotUnderscore
}

func (w *watcher) processSidecar(path string) {
	target := sidecarTarget(path)
	st, err := os.Lstat(target)
	if err != nil {
		// Lone sidecar: unpack it into a new file named after the sidecar.
		res, err := unpackOne(path, "", w.cfg.Backend, sidecarStyleFor(w.cfg.Backend), false, false, io.Discard, true)
		if err != nil {
			w.events.add("error", "unpack", path, err.Error())
			return
		}
		w.events.add("info", "unpack", path, "-> "+filepath.Base(res.Output)+" ["+res.Backend+"]")
		w.markDone(res.Output)
		if w.cfg.AutoFixTC {
			w.fixTC(res.Output)
			w.markDone(res.Output)
		}
		return
	}
	if st.IsDir() {
		return
	}
	ad, err := fork.ReadSidecar(path)
	if err != nil {
		w.events.add("warn", "skip", path, "unreadable AppleDouble sidecar: "+err.Error())
		return
	}
	var m fork.Meta
	if fi, ok := ad.FinderInfo(); ok {
		m.FinderInfo = fi
		m.HasFinder = true
	}
	if rs, ok := ad.Get(fork.IDResourceFork); ok && len(rs) > 0 {
		m.ResourceFork = rs
		m.HasResource = true
	}
	if !m.HasFinder && !m.HasResource {
		return
	}
	be, style, err := fork.ChooseBackend(target, w.cfg.Backend)
	if err != nil {
		w.events.add("error", "merge", path, err.Error())
		return
	}
	// If the target already stores metadata in the destination backend, do not
	// overwrite it with the sidecar copy.
	if obj, err := fork.Load(target); err == nil && obj.Backend == be && be == fork.BackendXattr && w.cfg.Backend == "xattr" {
		if obj.Meta.HasFinder || obj.Meta.HasResource {
			return
		}
	}
	if err := fork.StoreMeta(target, be, style, m); err != nil {
		if be == fork.BackendXattr && archive.IsXattrTooBig(err) {
			// The resource fork does not fit in an xattr on this filesystem
			// (ext4 caps one value at 4 KiB). Leave the sidecar in place; it
			// still carries the fork.
			w.events.add("info", "skip", path, "resource fork too large for xattr; keeping AppleDouble sidecar for "+filepath.Base(target))
			w.markDone(path)
			return
		}
		w.events.add("error", "merge", path, err.Error())
		return
	}
	w.events.add("info", "merge", path, "AppleDouble pair -> "+filepath.Base(target)+" ["+be+"]")
	w.markDone(path) // writing metadata may touch the sidecar itself
	w.markDone(target)
	if w.cfg.AutoFixTC {
		w.fixTC(target)
		w.markDone(target)
	}
}

// fixTC fills missing Type/Creator codes on one live file.
func (w *watcher) fixTC(path string) {
	base := filepath.Base(path)
	if isSidecarPath(path) || strings.HasPrefix(base, ".") {
		return
	}
	if fork.IsAppleIIFile(path) {
		return
	}
	obj, err := fork.Load(path)
	if err != nil || obj.IsDir {
		return
	}
	fi := obj.Meta.FinderInfo
	curT, curC := fi.Type(), fi.Creator()
	missing := !obj.Meta.HasFinder || fork.IsBlank(curT) || fork.IsBlank(curC)
	if !missing {
		return
	}
	if err := fork.LoadData(obj); err != nil {
		return
	}
	m, ok := w.detector().Detect(base, obj.DataFork)
	if !ok {
		return
	}
	newT, newC := m.Type, m.Creator
	if obj.Meta.HasFinder {
		if !fork.IsBlank(curT) {
			newT = curT
		}
		if !fork.IsBlank(curC) {
			newC = curC
		}
	}
	if obj.Meta.HasFinder && newT == curT && newC == curC {
		return
	}
	_ = fi.SetType(newT)
	_ = fi.SetCreator(newC)
	be, style, err := fork.ChooseBackend(path, w.cfg.Backend)
	if err == nil {
		err = fork.StoreMeta(path, be, style, fork.Meta{FinderInfo: fi, HasFinder: true})
	}
	if err != nil {
		w.events.add("error", "fix-tc", path, err.Error())
		return
	}
	w.markSidecarsDone(path)
	w.events.add("info", "fix-tc", path, fmt.Sprintf("%s/%s -> %s/%s (%s)", code(curT), code(curC), code(newT), code(newC), m.Rule))
}

// markSidecarsDone records the current state of path's sidecars so metadata
// writes made by the daemon itself are not treated as new arrivals.
func (w *watcher) markSidecarsDone(path string) {
	dir, base := filepath.Dir(path), filepath.Base(path)
	for _, sp := range []string{filepath.Join(dir, "._"+base), filepath.Join(dir, ".AppleDouble", base)} {
		w.markDone(sp)
	}
}

func (w *watcher) stats() (int, time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.scans, w.lastRun
}
