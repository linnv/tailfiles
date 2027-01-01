package main

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeFileAt(t *testing.T, path, content string, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func names(entries []Entry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Name
	}
	return out
}

func TestListSortedByNameAndDate(t *testing.T) {
	home := t.TempDir()
	browser, err := NewBrowser([]string{home})
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	if err := os.MkdirAll(filepath.Join(home, "zdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "adir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(home, "zdir"), base.Add(1*time.Hour), base.Add(1*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(home, "adir"), base.Add(2*time.Hour), base.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	writeFileAt(t, filepath.Join(home, "beta.txt"), "b", base.Add(3*time.Hour))
	writeFileAt(t, filepath.Join(home, "Alpha.txt"), "a", base.Add(4*time.Hour))

	cases := []struct {
		sort, order string
		want        []string
	}{
		{"name", "asc", []string{"adir", "zdir", "Alpha.txt", "beta.txt"}},
		{"name", "desc", []string{"zdir", "adir", "beta.txt", "Alpha.txt"}},
		{"date", "desc", []string{"Alpha.txt", "beta.txt", "adir", "zdir"}},
		{"date", "asc", []string{"zdir", "adir", "beta.txt", "Alpha.txt"}},
	}
	for _, tc := range cases {
		_, entries, err := browser.ListSorted(home, tc.sort, tc.order)
		if err != nil {
			t.Fatalf("ListSorted(%s,%s): %v", tc.sort, tc.order, err)
		}
		got := names(entries)
		if len(got) != len(tc.want) {
			t.Fatalf("%s/%s got %v want %v", tc.sort, tc.order, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%s/%s got %v want %v", tc.sort, tc.order, got, tc.want)
			}
		}
	}
}

func TestPinStoreLimitPersistRewriteAndPrune(t *testing.T) {
	pinFile := filepath.Join(t.TempDir(), "tailfiles", "pins.json")
	store := newPinStore(pinFile)
	for i := 0; i < MaxPins; i++ {
		p := filepath.Join("/srv/tailfiles", "dir-"+itoa(i), "item")
		added, err := store.Add(p)
		if err != nil || !added {
			t.Fatalf("Add %d: added=%v err=%v", i, added, err)
		}
	}
	if added, err := store.Add(filepath.Join("/srv/tailfiles", "dir-0", "item")); err != nil || added {
		t.Fatalf("duplicate Add: added=%v err=%v", added, err)
	}
	if _, err := store.Add("/srv/tailfiles/overflow"); !errors.Is(err, errPinLimit) {
		t.Fatalf("expected errPinLimit, got %v", err)
	}
	reloaded := newPinStore(pinFile)
	if len(reloaded.List()) != MaxPins {
		t.Fatalf("persisted pins=%d want %d", len(reloaded.List()), MaxPins)
	}
	if err := reloaded.RewritePrefix(filepath.Join("/srv/tailfiles", "dir-0", "item"), filepath.Join("/srv/tailfiles", "archived", "dir-0", "item")); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range reloaded.List() {
		if p == filepath.Join("/srv/tailfiles", "archived", "dir-0", "item") {
			found = true
		}
	}
	if !found {
		t.Fatalf("prefix rewrite missing: %v", reloaded.List())
	}
	if err := reloaded.Prune(func(p string) bool { return p == filepath.Join("/srv/tailfiles", "archived", "dir-0", "item") }); err != nil {
		t.Fatal(err)
	}
	if len(reloaded.List()) != 1 {
		t.Fatalf("prune result=%v", reloaded.List())
	}
}

func postFormJSON(t *testing.T, target string, values url.Values) (*http.Response, map[string]any) {
	t.Helper()
	resp, err := http.PostForm(target, values)
	if err != nil {
		t.Fatalf("POST %s: %v", target, err)
	}
	defer resp.Body.Close()
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return resp, body
}

func newPinServer(t *testing.T) (*httptest.Server, string, string) {
	t.Helper()
	home := t.TempDir()
	tmp := t.TempDir()
	browser, err := NewBrowser([]string{home, tmp})
	if err != nil {
		t.Fatal(err)
	}
	pinFile := filepath.Join(t.TempDir(), "pins.json")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	server := httptest.NewServer(newServerWithPinFile(browser, logger, pinFile))
	t.Cleanup(server.Close)
	return server, home, pinFile
}

func TestPinUnpinEndpointsAndLimit(t *testing.T) {
	server, home, pinFile := newPinServer(t)
	docs := filepath.Join(home, "docs")
	if err := os.Mkdir(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	resp, body := postFormJSON(t, server.URL+"/api/pin", url.Values{"path": {docs}})
	if resp.StatusCode != http.StatusOK || body["pinned"] != docs {
		t.Fatalf("pin status=%d body=%v", resp.StatusCode, body)
	}
	_, listBody := getJSON(t, server.URL+"/api/list?path="+url.QueryEscape(home))
	pins, _ := listBody["pins"].([]any)
	if len(pins) != 1 {
		t.Fatalf("list pins=%v", listBody["pins"])
	}
	if _, err := os.Stat(pinFile); err != nil {
		t.Fatalf("pin file missing: %v", err)
	}

	resp, body = postFormJSON(t, server.URL+"/api/unpin", url.Values{"path": {docs}})
	if resp.StatusCode != http.StatusOK || body["removed"] != true {
		t.Fatalf("unpin status=%d body=%v", resp.StatusCode, body)
	}

	// Pin outside roots must be rejected.
	outside := t.TempDir()
	resp, _ = postFormJSON(t, server.URL+"/api/pin", url.Values{"path": {outside}})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("outside pin status=%d", resp.StatusCode)
	}

	for i := 0; i < MaxPins; i++ {
		dir := filepath.Join(home, "pin-"+string(rune('A'+i%26))+"-"+itoa(i))
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		resp, body := postFormJSON(t, server.URL+"/api/pin", url.Values{"path": {dir}})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("pin %d status=%d body=%v", i, resp.StatusCode, body)
		}
	}
	extra := filepath.Join(home, "overflow")
	if err := os.Mkdir(extra, 0o755); err != nil {
		t.Fatal(err)
	}
	resp, body = postFormJSON(t, server.URL+"/api/pin", url.Values{"path": {extra}})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("31st pin status=%d body=%v", resp.StatusCode, body)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func TestArchiveEndpointMovesItemsAndUpdatesPins(t *testing.T) {
	server, home, _ := newPinServer(t)
	if err := os.MkdirAll(filepath.Join(home, "target", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFileAt(t, filepath.Join(home, "target", "x.txt"), "new", time.Now())
	writeFileAt(t, filepath.Join(home, "target", "sub", "y.txt"), "y", time.Now())
	writeFileAt(t, filepath.Join(home, "target", "archived", "x.txt"), "old", time.Now())

	resp, body := postFormJSON(t, server.URL+"/api/pin", url.Values{"path": {filepath.Join(home, "target", "sub")}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pin status=%d body=%v", resp.StatusCode, body)
	}

	resp, body = postFormJSON(t, server.URL+"/api/archive", url.Values{"path": {filepath.Join(home, "target")}})
	if resp.StatusCode != http.StatusOK || body["moved"] != float64(2) {
		t.Fatalf("archive status=%d body=%v", resp.StatusCode, body)
	}
	archived := filepath.Join(home, "target", "archived")
	if data, err := os.ReadFile(filepath.Join(archived, "x.txt")); err != nil || string(data) != "old" {
		t.Fatalf("existing archived/x.txt changed: %q err=%v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(archived, "x (2).txt")); err != nil || string(data) != "new" {
		t.Fatalf("collision file missing: %q err=%v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(archived, "sub", "y.txt")); err != nil || string(data) != "y" {
		t.Fatalf("moved sub file: %q err=%v", data, err)
	}
	if _, err := os.Stat(filepath.Join(home, "target", "x.txt")); !os.IsNotExist(err) {
		t.Fatalf("original x.txt still exists: %v", err)
	}
	_, listBody := getJSON(t, server.URL+"/api/list?path="+url.QueryEscape(home))
	pins, _ := listBody["pins"].([]any)
	if len(pins) != 1 {
		t.Fatalf("pins after archive=%v", listBody["pins"])
	}
	pinObj, _ := pins[0].(map[string]any)
	wantPin := filepath.Join(archived, "sub")
	if pinObj["path"] != wantPin {
		t.Fatalf("pin path=%v want %s", pinObj["path"], wantPin)
	}
}

func TestArchiveErrorsAndSortingHTTP(t *testing.T) {
	server, home, _ := newPinServer(t)
	writeFileAt(t, filepath.Join(home, "old.txt"), "old", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	writeFileAt(t, filepath.Join(home, "new.txt"), "new", time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	_, body := getJSON(t, server.URL+"/api/list?path="+url.QueryEscape(home)+"&sort=date&order=desc")
	entries, _ := body["entries"].([]any)
	if len(entries) != 2 {
		t.Fatalf("entries=%v", body["entries"])
	}
	first, _ := entries[0].(map[string]any)
	second, _ := entries[1].(map[string]any)
	if first["name"] != "new.txt" || second["name"] != "old.txt" {
		t.Fatalf("date desc order=%v,%v", first["name"], second["name"])
	}

	// archived exists as a file -> 409.
	writeFileAt(t, filepath.Join(home, "archived"), "not a dir", time.Now())
	resp, _ := postFormJSON(t, server.URL+"/api/archive", url.Values{"path": {home}})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("archive over file status=%d", resp.StatusCode)
	}
}
