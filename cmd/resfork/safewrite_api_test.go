package main

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func uploadBytes(t *testing.T, url, name string, data []byte, extra map[string]string) (int, string) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(data); err != nil {
		t.Fatal(err)
	}
	for k, v := range extra {
		_ = mw.WriteField(k, v)
	}
	_ = mw.Close()
	req, _ := http.NewRequest(http.MethodPost, url, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestUploadRefusesExistingFile(t *testing.T) {
	ts, root := newUploadTestServer(t, nil)
	dest := filepath.Join(root, "readme.txt")
	if err := os.WriteFile(dest, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, body := uploadBytes(t, ts.URL+"/api/upload", "readme.txt", []byte("new"), nil)
	if code != http.StatusConflict {
		t.Fatalf("status %d body %s, want 409", code, body)
	}
	if !bytes.Contains([]byte(body), []byte("already exists")) {
		t.Fatalf("message %s", body)
	}
	got, _ := os.ReadFile(dest)
	if string(got) != "original" {
		t.Fatalf("upload replaced file with %q", got)
	}

	code, body = uploadBytes(t, ts.URL+"/api/upload", "readme.txt", []byte("new"), map[string]string{"overwrite": "true"})
	if code != http.StatusOK {
		t.Fatalf("overwrite status %d body %s", code, body)
	}
	got, _ = os.ReadFile(dest)
	if string(got) != "new" {
		t.Fatalf("overwrite wrote %q", got)
	}

	code, body = uploadBytes(t, ts.URL+"/api/upload?overwrite=true", "fresh.txt", []byte("fresh"), nil)
	if code != http.StatusOK {
		t.Fatalf("new upload status %d body %s", code, body)
	}
}
