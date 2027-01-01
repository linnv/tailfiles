package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const MaxPins = 30

var errPinLimit = errors.New("pin limit reached (max 30)")

// PinStore 持久化置顶文件夹列表（最多 MaxPins 个），写入使用临时文件 + 原子替换。
type PinStore struct {
	mu   sync.Mutex
	file string
	pins []string
}

type pinFilePayload struct {
	Pins []string `json:"pins"`
}

func defaultPinFile() string {
	if v := strings.TrimSpace(os.Getenv("TAILFILES_PINS_FILE")); v != "" {
		return v
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "tailfiles", "pins.json")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".config", "tailfiles", "pins.json")
	}
	return "tailfiles-pins.json"
}

func newPinStore(file string) *PinStore {
	store := &PinStore{file: file}
	store.load()
	return store
}

func (s *PinStore) load() {
	raw, err := os.ReadFile(s.file)
	if err != nil {
		return
	}
	var payload pinFilePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return
	}
	seen := make(map[string]bool, len(payload.Pins))
	pins := make([]string, 0, len(payload.Pins))
	for _, p := range payload.Pins {
		p = filepath.Clean(strings.TrimSpace(p))
		if p == "" || !filepath.IsAbs(p) || seen[p] {
			continue
		}
		if len(pins) >= MaxPins {
			break
		}
		seen[p] = true
		pins = append(pins, p)
	}
	s.pins = pins
}

func (s *PinStore) saveLocked() error {
	dir := filepath.Dir(s.file)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	payload := pinFilePayload{Pins: append([]string(nil), s.pins...)}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".pins-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Chmod(name, 0o600); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, s.file); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

func (s *PinStore) List() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.pins))
	copy(out, s.pins)
	return out
}

func (s *PinStore) Contains(path string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.pins {
		if p == path {
			return true
		}
	}
	return false
}

func (s *PinStore) Add(path string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.pins {
		if p == path {
			return false, nil
		}
	}
	if len(s.pins) >= MaxPins {
		return false, errPinLimit
	}
	s.pins = append(s.pins, path)
	if err := s.saveLocked(); err != nil {
		s.pins = s.pins[:len(s.pins)-1]
		return false, err
	}
	return true, nil
}

func (s *PinStore) Remove(path string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i, p := range s.pins {
		if p == path {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false, nil
	}
	s.pins = append(s.pins[:idx], s.pins[idx+1:]...)
	if err := s.saveLocked(); err != nil {
		return false, err
	}
	return true, nil
}

// RewritePrefix 在目录被归档移动后同步更新置顶路径（旧路径前缀替换为新路径）。
func (s *PinStore) RewritePrefix(from, to string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	from = filepath.Clean(from)
	to = filepath.Clean(to)
	prefix := from + string(os.PathSeparator)
	changed := false
	seen := make(map[string]bool, len(s.pins))
	next := make([]string, 0, len(s.pins))
	for _, p := range s.pins {
		updated := p
		if p == from {
			updated = to
		} else if strings.HasPrefix(p, prefix) {
			updated = filepath.Join(to, strings.TrimPrefix(p, prefix))
		}
		if updated != p {
			changed = true
		}
		if seen[updated] {
			changed = true
			continue
		}
		seen[updated] = true
		next = append(next, updated)
	}
	if !changed {
		return nil
	}
	old := s.pins
	s.pins = next
	if err := s.saveLocked(); err != nil {
		s.pins = old
		return err
	}
	return nil
}

// Prune removes stale pins (deleted/moved folders) so they do not consume the 30-pin limit.
func (s *PinStore) Prune(valid func(string) bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make([]string, 0, len(s.pins))
	changed := false
	for _, p := range s.pins {
		if valid(p) {
			next = append(next, p)
		} else {
			changed = true
		}
	}
	if !changed {
		return nil
	}
	old := s.pins
	s.pins = next
	if err := s.saveLocked(); err != nil {
		s.pins = old
		return err
	}
	return nil
}
