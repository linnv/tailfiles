package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func newTestBrowser(t *testing.T) (*Browser, string) {
	t.Helper()
	home := t.TempDir()
	tmp := t.TempDir()
	browser, err := NewBrowser([]string{home, tmp})
	if err != nil {
		t.Fatalf("NewBrowser: %v", err)
	}
	return browser, home
}

func TestListRootsAndSorting(t *testing.T) {
	browser, home := newTestBrowser(t)
	if err := os.Mkdir(filepath.Join(home, "zeta"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "alpha.txt"), []byte("alpha"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "Beta.txt"), []byte("beta"), 0o644); err != nil {
		t.Fatal(err)
	}

	path, roots, err := browser.List("/")
	if err != nil {
		t.Fatalf("List virtual root: %v", err)
	}
	if path != "/" || len(roots) != 2 {
		t.Fatalf("virtual root: path=%q roots=%d", path, len(roots))
	}
	if !roots[0].IsRoot || !roots[1].IsRoot {
		t.Fatalf("virtual root entries must be roots: %+v", roots)
	}

	_, entries, err := browser.List(home)
	if err != nil {
		t.Fatalf("List home: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(entries))
	}
	if !entries[0].IsDir || entries[0].Name != "zeta" {
		t.Fatalf("expected directory first, got %+v", entries[0])
	}
	if entries[1].Name != "alpha.txt" || entries[2].Name != "Beta.txt" {
		t.Fatalf("expected case-insensitive file sort, got %q then %q", entries[1].Name, entries[2].Name)
	}
}

func TestResolveRejectsOutsideRootsAndSymlinkEscape(t *testing.T) {
	browser, home := newTestBrowser(t)
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := browser.resolveExisting(outsideFile); !errors.Is(err, errOutsideRoots) {
		t.Fatalf("outside file must be rejected, got %v", err)
	}
	if _, _, err := browser.resolveExisting(filepath.Join(home, "..", filepath.Base(outsideDir), "secret.txt")); !errors.Is(err, errOutsideRoots) {
		t.Fatalf("traversal must be rejected, got %v", err)
	}
	link := filepath.Join(home, "escape")
	if err := os.Symlink(outsideFile, link); err != nil {
		t.Fatal(err)
	}
	if _, _, err := browser.resolveExisting(link); !errors.Is(err, errOutsideRoots) {
		t.Fatalf("symlink escape must be rejected, got %v", err)
	}
	insideLink := filepath.Join(home, "inside-link")
	if err := os.Symlink(filepath.Join(home, "alpha.txt"), insideLink); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "alpha.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := browser.resolveExisting(insideLink); err != nil {
		t.Fatalf("symlink within root should work: %v", err)
	}
}

func TestCreateDirUploadTargetAndDelete(t *testing.T) {
	browser, home := newTestBrowser(t)
	target, err := browser.CreateDir(home, "new-folder")
	if err != nil {
		t.Fatalf("CreateDir: %v", err)
	}
	if target != filepath.Join(home, "new-folder") {
		t.Fatalf("unexpected target %q", target)
	}
	if _, err := browser.CreateDir(home, "new-folder"); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("expected ErrExist, got %v", err)
	}
	if _, err := browser.CreateDir(home, "../evil"); !errors.Is(err, errInvalidName) {
		t.Fatalf("expected invalid name, got %v", err)
	}

	uploadTarget, err := browser.UploadTarget(home, "../nested/photo.jpg")
	if err != nil {
		t.Fatalf("UploadTarget: %v", err)
	}
	if uploadTarget != filepath.Join(home, "photo.jpg") {
		t.Fatalf("upload target escaped root: %q", uploadTarget)
	}
	if _, err := browser.UploadTarget(home, ".."); !errors.Is(err, errInvalidName) {
		t.Fatalf("expected invalid name, got %v", err)
	}

	if err := os.WriteFile(uploadTarget, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := browser.Delete(uploadTarget); err != nil {
		t.Fatalf("Delete file: %v", err)
	}
	if _, err := os.Stat(uploadTarget); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file should be gone, got %v", err)
	}
	if err := browser.Delete(target); err != nil {
		t.Fatalf("Delete dir: %v", err)
	}
	if err := browser.Delete(home); !errors.Is(err, errOutsideRoots) {
		t.Fatalf("root delete must be rejected, got %v", err)
	}
}
