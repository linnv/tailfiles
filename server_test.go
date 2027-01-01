package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	home := t.TempDir()
	tmp := t.TempDir()
	browser, err := NewBrowser([]string{home, tmp})
	if err != nil {
		t.Fatalf("NewBrowser: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	pinFile := filepath.Join(t.TempDir(), "pins.json")
	server := httptest.NewServer(newServerWithPinFile(browser, logger, pinFile))
	t.Cleanup(server.Close)
	return server, home
}

func getJSON(t *testing.T, target string) (*http.Response, map[string]any) {
	t.Helper()
	resp, err := http.Get(target)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	defer resp.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode %s: %v", target, err)
	}
	return resp, body
}

func TestIndexListAndView(t *testing.T) {
	server, home := newTestServer(t)
	filePath := filepath.Join(home, "hello.txt")
	if err := os.WriteFile(filePath, []byte("hello over tailscale\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	htmlPath := filepath.Join(home, "page.html")
	if err := os.WriteFile(htmlPath, []byte("<script>alert(1)</script>"), 0o644); err != nil {
		t.Fatal(err)
	}

	resp, err := http.Get(server.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Contains(page, []byte("Tailfiles")) {
		t.Fatalf("index status=%d body=%q", resp.StatusCode, string(page[:min(len(page), 80)]))
	}

	status, body := getJSON(t, server.URL+"/api/list?path="+url.QueryEscape(home))
	if status.StatusCode != http.StatusOK {
		t.Fatalf("list status=%d body=%v", status.StatusCode, body)
	}
	entries, _ := body["entries"].([]any)
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %v", body)
	}

	resp, err = http.Get(server.URL + "/api/view?path=" + url.QueryEscape(filePath))
	if err != nil {
		t.Fatal(err)
	}
	content, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("view status=%d", resp.StatusCode)
	}
	if string(content) != "hello over tailscale\n" {
		t.Fatalf("unexpected content %q", content)
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
		t.Fatalf("content type = %q", resp.Header.Get("Content-Type"))
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "inline") {
		t.Fatalf("content disposition = %q", resp.Header.Get("Content-Disposition"))
	}

	resp, err = http.Get(server.URL + "/api/view?path=" + url.QueryEscape(filePath) + "&download=1")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("download disposition = %q", resp.Header.Get("Content-Disposition"))
	}

	resp, err = http.Get(server.URL + "/api/view?path=" + url.QueryEscape(htmlPath))
	if err != nil {
		t.Fatal(err)
	}
	content, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
		t.Fatalf("HTML must be downgraded to text/plain, got %q", resp.Header.Get("Content-Type"))
	}
	if strings.Contains(resp.Header.Get("Content-Type"), "html") {
		t.Fatalf("HTML content type must not be served: %q", resp.Header.Get("Content-Type"))
	}
	if string(content) != "<script>alert(1)</script>" {
		t.Fatalf("HTML content mismatch: %q", content)
	}
}

func TestViewTraversalAndOutsideRejected(t *testing.T) {
	server, home := newTestServer(t)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/etc/passwd", outside, link} {
		resp, body := getJSON(t, server.URL+"/api/view?path="+url.QueryEscape(p))
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("path %q status=%d body=%v", p, resp.StatusCode, body)
		}
	}
}

func TestUploadMkdirDelete(t *testing.T) {
	server, home := newTestServer(t)

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("file", "photo.jpg")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("fake-image-data"))
	_ = writer.Close()
	resp, err := http.Post(server.URL+"/api/upload?path="+url.QueryEscape(home), writer.FormDataContentType(), &buf)
	if err != nil {
		t.Fatal(err)
	}
	var uploadBody map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&uploadBody)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("upload status=%d body=%v", resp.StatusCode, uploadBody)
	}
	uploaded, _ := os.ReadFile(filepath.Join(home, "photo.jpg"))
	if string(uploaded) != "fake-image-data" {
		t.Fatalf("uploaded content %q", uploaded)
	}

	form := url.Values{"path": {home}, "name": {"docs"}}
	resp, err = http.PostForm(server.URL+"/api/mkdir", form)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("mkdir status=%d", resp.StatusCode)
	}
	if info, err := os.Stat(filepath.Join(home, "docs")); err != nil || !info.IsDir() {
		t.Fatalf("mkdir failed: %v", err)
	}

	resp, err = http.PostForm(server.URL+"/api/delete", url.Values{"path": {filepath.Join(home, "photo.jpg")}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete status=%d", resp.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(home, "photo.jpg")); !os.IsNotExist(err) {
		t.Fatalf("file still exists: %v", err)
	}

	resp, err = http.PostForm(server.URL+"/api/delete", url.Values{"path": {home}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("root delete status=%d", resp.StatusCode)
	}
}
