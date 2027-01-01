package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

var (
	errOutsideRoots = errors.New("path is outside the allowed roots")
	errInvalidName  = errors.New("invalid file or folder name")
	errNotDir       = errors.New("path is not a directory")
	errArchivedFile = errors.New("archived exists and is not a directory")
)

type Root struct {
	Label string `json:"label"`
	Path  string `json:"path"`
}

type Entry struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	IsDir   bool      `json:"is_dir"`
	IsRoot  bool      `json:"is_root,omitempty"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"mod_time"`
	Mode    string    `json:"mode"`
	Kind    string    `json:"kind"`
}

type Browser struct {
	roots []Root
}

func NewBrowser(paths []string) (*Browser, error) {
	if len(paths) == 0 {
		return nil, errors.New("at least one root directory is required")
	}
	seen := make(map[string]bool, len(paths))
	roots := make([]Root, 0, len(paths))
	for _, raw := range paths {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		abs, err := filepath.Abs(raw)
		if err != nil {
			return nil, fmt.Errorf("resolve root %q: %w", raw, err)
		}
		resolved, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return nil, fmt.Errorf("resolve root %q: %w", raw, err)
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return nil, fmt.Errorf("stat root %q: %w", raw, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("root %q is not a directory", raw)
		}
		if seen[resolved] {
			continue
		}
		seen[resolved] = true
		roots = append(roots, Root{Label: rootLabel(resolved), Path: resolved})
	}
	if len(roots) == 0 {
		return nil, errors.New("no valid root directories")
	}
	return &Browser{roots: roots}, nil
}

func rootLabel(path string) string {
	if home, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == path {
		return "~"
	}
	return filepath.Base(path)
}

func (b *Browser) Roots() []Root {
	out := make([]Root, len(b.roots))
	copy(out, b.roots)
	return out
}

func (b *Browser) withinRoots(resolved string) bool {
	resolved = filepath.Clean(resolved)
	for _, root := range b.roots {
		if resolved == root.Path || strings.HasPrefix(resolved, root.Path+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

func (b *Browser) isRoot(resolved string) bool {
	for _, root := range b.roots {
		if resolved == root.Path {
			return true
		}
	}
	return false
}

func (b *Browser) resolveExisting(p string) (string, os.FileInfo, error) {
	if p == "" || !filepath.IsAbs(p) {
		return "", nil, errOutsideRoots
	}
	clean := filepath.Clean(p)
	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", nil, err
	}
	if !b.withinRoots(resolved) {
		return "", nil, errOutsideRoots
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", nil, err
	}
	return resolved, info, nil
}

func (b *Browser) resolveDir(p string) (string, error) {
	resolved, info, err := b.resolveExisting(p)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errNotDir
	}
	return resolved, nil
}

type ArchiveMove struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type ArchiveResult struct {
	Dir   string        `json:"dir"`
	Moved []ArchiveMove `json:"moved"`
}

func normalizeSort(sortBy, order string) (string, string) {
	switch strings.ToLower(strings.TrimSpace(sortBy)) {
	case "date", "modified", "mtime", "time":
		sortBy = "date"
	default:
		sortBy = "name"
	}
	order = strings.ToLower(strings.TrimSpace(order))
	if order != "asc" && order != "desc" {
		if sortBy == "date" {
			order = "desc"
		} else {
			order = "asc"
		}
	}
	return sortBy, order
}

func compareNames(a, b Entry) int {
	left := strings.ToLower(a.Name)
	right := strings.ToLower(b.Name)
	switch {
	case left < right:
		return -1
	case left > right:
		return 1
	case a.Name < b.Name:
		return -1
	case a.Name > b.Name:
		return 1
	default:
		return 0
	}
}

func sortEntries(entries []Entry, sortBy, order string) {
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if sortBy == "name" && a.IsDir != b.IsDir {
			return a.IsDir
		}
		var cmp int
		if sortBy == "date" {
			switch {
			case a.ModTime.Before(b.ModTime):
				cmp = -1
			case a.ModTime.After(b.ModTime):
				cmp = 1
			default:
				cmp = compareNames(a, b)
			}
		} else {
			cmp = compareNames(a, b)
		}
		if order == "desc" {
			return cmp > 0
		}
		return cmp < 0
	})
}

func (b *Browser) List(p string) (string, []Entry, error) {
	return b.ListSorted(p, "name", "asc")
}

// ListSorted 列出目录并按文件名（name）或修改时间（date）排序；name 排序时目录优先。
func (b *Browser) ListSorted(p, sortBy, order string) (string, []Entry, error) {
	sortBy, order = normalizeSort(sortBy, order)
	if p == "" || filepath.Clean(p) == "/" {
		entries := make([]Entry, 0, len(b.roots))
		for _, root := range b.roots {
			info, err := os.Stat(root.Path)
			if err != nil {
				return "", nil, err
			}
			entries = append(entries, Entry{
				Name:    root.Label,
				Path:    root.Path,
				IsDir:   true,
				IsRoot:  true,
				ModTime: info.ModTime(),
				Mode:    info.Mode().String(),
				Kind:    "dir",
			})
		}
		sortEntries(entries, sortBy, order)
		return "/", entries, nil
	}
	resolved, err := b.resolveDir(p)
	if err != nil {
		return "", nil, err
	}
	dirEntries, err := os.ReadDir(resolved)
	if err != nil {
		return "", nil, err
	}
	entries := make([]Entry, 0, len(dirEntries))
	for _, de := range dirEntries {
		full := filepath.Join(resolved, de.Name())
		info, err := de.Info()
		if err != nil {
			continue
		}
		isDir := info.IsDir()
		kind := "file"
		if isDir {
			kind = "dir"
		} else if info.Mode()&os.ModeSymlink != 0 {
			kind = "symlink"
			if target, err := os.Stat(full); err == nil && target.IsDir() {
				isDir = true
				kind = "dir"
			}
		}
		entries = append(entries, Entry{
			Name:    de.Name(),
			Path:    full,
			IsDir:   isDir,
			Size:    info.Size(),
			ModTime: info.ModTime(),
			Mode:    info.Mode().String(),
			Kind:    kind,
		})
	}
	sortEntries(entries, sortBy, order)
	return resolved, entries, nil
}

func validateName(name string) error {
	if name == "" || name == "." || name == ".." {
		return errInvalidName
	}
	if strings.ContainsAny(name, "/\\\x00") {
		return errInvalidName
	}
	if strings.TrimSpace(name) == "" {
		return errInvalidName
	}
	return nil
}

func cleanUploadName(raw string) (string, error) {
	raw = strings.ReplaceAll(raw, "\\", "/")
	name := filepath.Base(raw)
	if err := validateName(name); err != nil {
		return "", err
	}
	return name, nil
}

func (b *Browser) CreateDir(dirPath, name string) (string, error) {
	if err := validateName(name); err != nil {
		return "", err
	}
	dir, err := b.resolveDir(dirPath)
	if err != nil {
		return "", err
	}
	target := filepath.Join(dir, name)
	if _, err := os.Lstat(target); err == nil {
		return "", fs.ErrExist
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := os.Mkdir(target, 0o755); err != nil {
		return "", err
	}
	return target, nil
}

func (b *Browser) UploadTarget(dirPath, rawName string) (string, error) {
	name, err := cleanUploadName(rawName)
	if err != nil {
		return "", err
	}
	dir, err := b.resolveDir(dirPath)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

func (b *Browser) Delete(p string) error {
	if p == "" || !filepath.IsAbs(p) {
		return errOutsideRoots
	}
	clean := filepath.Clean(p)
	if clean == "/" {
		return errOutsideRoots
	}
	parent := filepath.Dir(clean)
	base := filepath.Base(clean)
	if err := validateName(base); err != nil {
		return err
	}
	resolvedParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return err
	}
	if !b.withinRoots(resolvedParent) {
		return errOutsideRoots
	}
	target := filepath.Join(resolvedParent, base)
	if b.isRoot(target) {
		return errOutsideRoots
	}
	info, err := os.Lstat(target)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return os.RemoveAll(target)
	}
	return os.Remove(target)
}

func uniqueArchiveName(dir, name string, isDir bool) (string, error) {
	candidate := name
	for n := 2; ; n++ {
		_, err := os.Lstat(filepath.Join(dir, candidate))
		if errors.Is(err, os.ErrNotExist) {
			return candidate, nil
		}
		if err != nil {
			return "", err
		}
		if isDir {
			candidate = fmt.Sprintf("%s (%d)", name, n)
		} else {
			ext := filepath.Ext(name)
			base := strings.TrimSuffix(name, ext)
			if base == "" {
				base, ext = name, ""
			}
			candidate = fmt.Sprintf("%s (%d)%s", base, n, ext)
		}
	}
}

// ArchiveDir 把 dirPath 下的所有条目（除 archived 目录本身）移入 dirPath/archived。
// 目标已存在时自动追加编号，例如 image (2).png。
func (b *Browser) ArchiveDir(dirPath string) (ArchiveResult, error) {
	dir, err := b.resolveDir(dirPath)
	if err != nil {
		return ArchiveResult{}, err
	}
	archived := filepath.Join(dir, "archived")
	if info, lerr := os.Lstat(archived); lerr == nil {
		if !info.IsDir() {
			return ArchiveResult{}, errArchivedFile
		}
	} else if errors.Is(lerr, os.ErrNotExist) {
		if err := os.Mkdir(archived, 0o755); err != nil {
			return ArchiveResult{}, err
		}
	} else {
		return ArchiveResult{}, lerr
	}
	children, err := os.ReadDir(dir)
	if err != nil {
		return ArchiveResult{}, err
	}
	result := ArchiveResult{Dir: archived, Moved: make([]ArchiveMove, 0, len(children))}
	for _, child := range children {
		name := child.Name()
		if name == "archived" {
			continue
		}
		src := filepath.Join(dir, name)
		destName, err := uniqueArchiveName(archived, name, child.IsDir())
		if err != nil {
			return result, err
		}
		dest := filepath.Join(archived, destName)
		if err := os.Rename(src, dest); err != nil {
			return result, err
		}
		result.Moved = append(result.Moved, ArchiveMove{From: src, To: dest})
	}
	return result, nil
}
