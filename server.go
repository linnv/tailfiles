package main

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

//go:embed web/index.html
var webFS embed.FS

type Server struct {
	browser *Browser
	logger  *slog.Logger
	pins    *PinStore
	mux     *http.ServeMux
}

func NewServer(browser *Browser, logger *slog.Logger) *Server {
	return newServerWithPinFile(browser, logger, defaultPinFile())
}

func newServerWithPinFile(browser *Browser, logger *slog.Logger, pinFile string) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{
		browser: browser,
		logger:  logger,
		pins:    newPinStore(pinFile),
		mux:     http.NewServeMux(),
	}
	s.mux.HandleFunc("GET /{$}", s.handleIndex)
	s.mux.HandleFunc("GET /index.html", s.handleIndex)
	s.mux.HandleFunc("GET /api/list", s.handleList)
	s.mux.HandleFunc("GET /api/pins", s.handlePins)
	s.mux.HandleFunc("POST /api/pin", s.handlePin)
	s.mux.HandleFunc("POST /api/unpin", s.handleUnpin)
	s.mux.HandleFunc("POST /api/archive", s.handleArchive)
	s.mux.HandleFunc("POST /api/upload", s.handleUpload)
	s.mux.HandleFunc("POST /api/mkdir", s.handleMkdir)
	s.mux.HandleFunc("POST /api/delete", s.handleDelete)
	s.mux.HandleFunc("GET /api/view", s.handleView)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rec := &statusWriter{ResponseWriter: w}
	rec.Header().Set("X-Content-Type-Options", "nosniff")
	rec.Header().Set("Referrer-Policy", "no-referrer")
	s.mux.ServeHTTP(rec, r)
	status := rec.status
	if status == 0 {
		status = http.StatusOK
	}
	s.logger.Info("request",
		"method", r.Method,
		"path", r.URL.Path,
		"status", status,
		"duration_ms", time.Since(start).Milliseconds(),
	)
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}

func (s *Server) handleIndex(w http.ResponseWriter, _ *http.Request) {
	page, err := webFS.ReadFile("web/index.html")
	if err != nil {
		http.Error(w, "index unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(page)
}

func (s *Server) pinEntries() []Entry {
	_ = s.pins.Prune(func(p string) bool {
		resolved, info, err := s.browser.resolveExisting(p)
		return err == nil && info.IsDir() && resolved == p
	})
	paths := s.pins.List()
	out := make([]Entry, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, p := range paths {
		resolved, info, err := s.browser.resolveExisting(p)
		if err != nil || !info.IsDir() || seen[resolved] {
			continue
		}
		seen[resolved] = true
		out = append(out, Entry{
			Name:    filepath.Base(resolved),
			Path:    resolved,
			IsDir:   true,
			ModTime: info.ModTime(),
			Mode:    info.Mode().String(),
			Kind:    "dir",
		})
	}
	return out
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	sortBy, order := normalizeSort(r.URL.Query().Get("sort"), r.URL.Query().Get("order"))
	resolved, entries, err := s.browser.ListSorted(p, sortBy, order)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":      resolved,
		"entries":   entries,
		"pins":      s.pinEntries(),
		"pin_limit": MaxPins,
		"sort":      sortBy,
		"order":     order,
	})
}

func (s *Server) handlePins(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"pins":      s.pinEntries(),
		"pin_limit": MaxPins,
	})
}

func (s *Server) handlePin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid form"})
		return
	}
	resolved, err := s.browser.resolveDir(r.FormValue("path"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	added, err := s.pins.Add(resolved)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"pinned":    resolved,
		"added":     added,
		"pins":      s.pinEntries(),
		"pin_limit": MaxPins,
	})
}

func (s *Server) handleUnpin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid form"})
		return
	}
	p := strings.TrimSpace(r.FormValue("path"))
	if p == "" || !filepath.IsAbs(p) {
		s.writeError(w, r, errOutsideRoots)
		return
	}
	clean := filepath.Clean(p)
	if !s.browser.withinRoots(clean) {
		s.writeError(w, r, errOutsideRoots)
		return
	}
	removed, err := s.pins.Remove(clean)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if !removed {
		if resolved, _, rerr := s.browser.resolveExisting(clean); rerr == nil && resolved != clean {
			removed, err = s.pins.Remove(resolved)
			if err != nil {
				s.writeError(w, r, err)
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"unpinned":  clean,
		"removed":   removed,
		"pins":      s.pinEntries(),
		"pin_limit": MaxPins,
	})
}

func (s *Server) handleArchive(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid form"})
		return
	}
	result, err := s.browser.ArchiveDir(r.FormValue("path"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	for _, move := range result.Moved {
		if err := s.pins.RewritePrefix(move.From, move.To); err != nil {
			s.logger.Warn("rewrite pins after archive failed", "from", move.From, "to", move.To, "error", err)
		}
	}
	names := make([]string, 0, len(result.Moved))
	for _, move := range result.Moved {
		names = append(names, filepath.Base(move.To))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"archived_dir": result.Dir,
		"moved":        len(result.Moved),
		"names":        names,
		"pins":         s.pinEntries(),
	})
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	dir := r.URL.Query().Get("path")
	if dir == "" {
		s.writeError(w, r, errOutsideRoots)
		return
	}
	if _, err := s.browser.resolveDir(dir); err != nil {
		s.writeError(w, r, err)
		return
	}
	reader, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "multipart/form-data is required"})
		return
	}
	uploaded := make([]string, 0)
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "could not read upload: " + err.Error()})
			return
		}
		if part.FormName() != "file" || part.FileName() == "" {
			_ = part.Close()
			continue
		}
		target, err := s.browser.UploadTarget(dir, part.FileName())
		if err != nil {
			_ = part.Close()
			s.writeError(w, r, err)
			return
		}
		tmp, err := os.CreateTemp(filepath.Dir(target), ".tailfiles-upload-*")
		if err != nil {
			_ = part.Close()
			s.writeError(w, r, err)
			return
		}
		_, copyErr := io.Copy(tmp, part)
		closeErr := tmp.Close()
		_ = part.Close()
		if copyErr != nil || closeErr != nil {
			_ = os.Remove(tmp.Name())
			if copyErr == nil {
				copyErr = closeErr
			}
			s.writeError(w, r, copyErr)
			return
		}
		if err := os.Chmod(tmp.Name(), 0o644); err != nil {
			_ = os.Remove(tmp.Name())
			s.writeError(w, r, err)
			return
		}
		if err := os.Rename(tmp.Name(), target); err != nil {
			_ = os.Remove(tmp.Name())
			s.writeError(w, r, err)
			return
		}
		uploaded = append(uploaded, filepath.Base(target))
	}
	writeJSON(w, http.StatusOK, map[string]any{"uploaded": uploaded})
}

func (s *Server) handleMkdir(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid form"})
		return
	}
	target, err := s.browser.CreateDir(r.FormValue("path"), r.FormValue("name"))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"path": target})
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid form"})
		return
	}
	p := r.FormValue("path")
	if err := s.browser.Delete(p); err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"deleted": p})
}

func (s *Server) handleView(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	resolved, info, err := s.browser.resolveExisting(p)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	if info.IsDir() {
		s.writeError(w, r, errNotDir)
		return
	}
	if !info.Mode().IsRegular() {
		s.writeError(w, r, fs.ErrNotExist)
		return
	}
	file, err := os.Open(resolved)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	defer file.Close()
	disposition := "inline"
	if r.URL.Query().Get("download") == "1" {
		disposition = "attachment"
	}
	if cd := mime.FormatMediaType(disposition, map[string]string{"filename": info.Name()}); cd != "" {
		w.Header().Set("Content-Disposition", cd)
	}
	w.Header().Set("Content-Type", detectContentType(file, resolved))
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}

func detectContentType(file *os.File, path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".html", ".htm", ".xhtml", ".svg", ".xml", ".js", ".mjs", ".cjs":
		return "text/plain; charset=utf-8"
	}
	if mediaType := mime.TypeByExtension(ext); mediaType != "" {
		base := strings.ToLower(strings.TrimSpace(strings.Split(mediaType, ";")[0]))
		switch base {
		case "text/html", "application/xhtml+xml", "image/svg+xml", "application/javascript", "text/javascript":
			return "text/plain; charset=utf-8"
		}
		if strings.HasPrefix(base, "text/") {
			return "text/plain; charset=utf-8"
		}
		return mediaType
	}
	sniff := make([]byte, 512)
	n, _ := file.ReadAt(sniff, 0)
	data := sniff[:n]
	detected := http.DetectContentType(data)
	base := strings.ToLower(strings.TrimSpace(strings.Split(detected, ";")[0]))
	switch base {
	case "text/html", "application/xhtml+xml", "image/svg+xml", "application/javascript", "text/javascript", "text/xml", "application/xml":
		return "text/plain; charset=utf-8"
	}
	if strings.HasPrefix(base, "text/") {
		return "text/plain; charset=utf-8"
	}
	if looksLikeText(data) {
		return "text/plain; charset=utf-8"
	}
	return "application/octet-stream"
}

func looksLikeText(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	if !utf8.Valid(data) {
		return false
	}
	for _, b := range data {
		if b == 0 {
			return false
		}
		if b < 0x20 && b != '\n' && b != '\r' && b != '\t' && b != '\f' {
			return false
		}
	}
	return true
}

func (s *Server) writeError(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusInternalServerError
	message := "internal error"
	switch {
	case errors.Is(err, errOutsideRoots):
		status = http.StatusForbidden
		message = err.Error()
	case errors.Is(err, errInvalidName), errors.Is(err, errNotDir):
		status = http.StatusBadRequest
		message = err.Error()
	case errors.Is(err, errPinLimit), errors.Is(err, errArchivedFile):
		status = http.StatusConflict
		message = err.Error()
	case errors.Is(err, fs.ErrNotExist):
		status = http.StatusNotFound
		message = "not found"
	case errors.Is(err, fs.ErrExist):
		status = http.StatusConflict
		message = "already exists"
	case errors.Is(err, fs.ErrPermission), errors.Is(err, os.ErrPermission):
		status = http.StatusForbidden
		message = "permission denied"
	default:
		s.logger.Error("request failed", "path", r.URL.Path, "error", err)
	}
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		slog.Default().Debug("write json", "error", fmt.Errorf("encode response: %w", err))
	}
}
