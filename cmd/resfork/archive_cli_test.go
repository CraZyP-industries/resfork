package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CraZyP-industries/resfork/internal/fork"
)

func sitMagic() []byte {
	b := make([]byte, 22)
	copy(b, "SIT!")
	copy(b[10:], "rLau")
	return b
}

func TestCLIUnpackArchiveMissingUnar(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "game.sit")
	if err := os.WriteFile(src, sitMagic(), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	t.Setenv("RESFORK_UNAR", "")
	code, _, errOut := cli(t, "unpack", "--json", src)
	if code == 0 {
		t.Fatal("expected failure without unar")
	}
	if !strings.Contains(errOut, "unar not found in PATH; install unar (apt install unar / brew install unar)") {
		t.Errorf("stderr = %q", errOut)
	}
}

func TestCLIUnpackArchiveReal(t *testing.T) {
	sample := "/workspace/resfork/archive-samples/stf/build/testfile.stuffit45_dlx.mac9.sit"
	if _, err := os.Stat(sample); err != nil {
		t.Skip("sample archive not present")
	}
	if _, err := exec.LookPath("unar"); err != nil {
		t.Skip("unar not installed")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	code, stdout, errOut := cli(t, "unpack", "--json", "--backend", "dotunderscore", "--out", out, sample)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	var res []unpackResult
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("json: %v\n%s", err, stdout)
	}
	if len(res) != 1 || res[0].Action != "unpacked" || res[0].Format != "stuffit" || res[0].Files != 6 {
		t.Fatalf("result = %+v", res)
	}
	obj, err := fork.Load(filepath.Join(out, "testfile.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if obj.Meta.FinderInfo.Type() != "TEXT" || obj.Meta.FinderInfo.Creator() != "ttxt" || len(obj.Meta.ResourceFork) != 332 {
		t.Errorf("testfile.txt metadata: %q/%q rsrc %d", obj.Meta.FinderInfo.Type(), obj.Meta.FinderInfo.Creator(), len(obj.Meta.ResourceFork))
	}
	if code, _, _ := cli(t, "unpack", "--backend", "dotunderscore", "--out", out, sample); code == 0 {
		t.Error("second unpack overwrote without --force")
	}
	// Dry run on a fresh directory writes nothing.
	out2 := filepath.Join(dir, "out2")
	if code, stdout, _ := cli(t, "unpack", "--dry-run", "--out", out2, sample); code != 0 || !strings.Contains(stdout, "would unpack") {
		t.Errorf("dry run: %d %s", code, stdout)
	}
	if _, err := os.Stat(out2); err == nil {
		t.Error("dry run created output")
	}
}

func TestWatcherUnpacksArchive(t *testing.T) {
	sample := "/workspace/resfork/archive-samples/mk/folders.sit"
	if _, err := os.Stat(sample); err != nil {
		t.Skip("sample archive not present")
	}
	if _, err := exec.LookPath("unar"); err != nil {
		t.Skip("unar not installed")
	}
	dir := t.TempDir()
	b, _ := os.ReadFile(sample)
	if err := os.WriteFile(filepath.Join(dir, "drop.sit"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := defaultServerConfig()
	cfg.Watch = dir
	cfg.Root = dir
	cfg.Backend = "dotunderscore"
	cfg.PollInterval = 50 * time.Millisecond
	events := newEventLog(50, nil)
	w, err := newWatcher(cfg, events, &sync.Mutex{})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		w.scan()
		if _, err := os.Stat(filepath.Join(dir, "Folder", "Sub", "readme.txt")); err == nil {
			break
		}
		time.Sleep(60 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(dir, "Folder", "Sub", "readme.txt")); err != nil {
		t.Fatalf("archive not unpacked by watcher: %v\n%+v", err, events.list())
	}
	// Later scans must not unpack the archive again.
	for i := 0; i < 4; i++ {
		w.scan()
	}
	unpacks := 0
	for _, e := range events.list() {
		if e.Action == "unpack" && strings.HasSuffix(e.Path, "drop.sit") {
			unpacks++
		}
	}
	if unpacks != 1 {
		t.Errorf("archive unpacked %d times: %+v", unpacks, events.list())
	}
	got, _ := os.ReadFile(filepath.Join(dir, "Folder", "Sub", "readme.txt"))
	if string(got) != "hello\n" {
		t.Errorf("readme.txt = %q", got)
	}
}
