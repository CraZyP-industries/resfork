package fork

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestWriteOutputRefusesExisting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.bin")
	if err := os.WriteFile(path, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := WriteOutput(path, []byte("replacement"), 0o644, false)
	if !errors.Is(err, ErrExists) {
		t.Fatalf("err = %v, want ErrExists", err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "original" {
		t.Fatalf("original changed to %q", got)
	}
	if err := WriteOutput(path, []byte("replacement"), 0o644, true); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(path)
	if string(got) != "replacement" {
		t.Fatalf("overwrite wrote %q", got)
	}
}

func TestWriteOutputNewFileAndFailedWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "new.bin")
	if err := WriteOutput(path, []byte("hello"), 0o644, false); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "hello" {
		t.Fatalf("got %q", got)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("temp files left: %d", len(entries))
	}

	orig := filepath.Join(dir, "keep.bin")
	if err := os.WriteFile(orig, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	err := WriteOutputFrom(orig, 0o644, true, func(w io.Writer) error {
		w.Write([]byte("partial"))
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	got, _ = os.ReadFile(orig)
	if string(got) != "keep" {
		t.Fatalf("failed overwrite destroyed original: %q", got)
	}
}

func TestCommitTempConcurrentExclusive(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "race.bin")
	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tmp := filepath.Join(dir, "tmp"+string(rune('a'+i)))
			if err := os.WriteFile(tmp, []byte{byte('A' + i)}, 0o644); err != nil {
				errs[i] = err
				return
			}
			errs[i] = CommitTemp(tmp, path, false)
		}(i)
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		} else if !errors.Is(err, ErrExists) {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d writers succeeded, want 1", ok)
	}
}

func TestWriteOutputRefusesDirectoryOnOverwrite(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteOutput(sub, []byte("x"), 0o644, true); err == nil {
		t.Fatal("expected error replacing a directory")
	}
	st, err := os.Stat(sub)
	if err != nil || !st.IsDir() {
		t.Fatal("directory was replaced")
	}
}
