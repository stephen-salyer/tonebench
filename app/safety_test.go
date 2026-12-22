package main

import (
	"math"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0644); err != nil {
		t.Fatal(err)
	}
}
func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDamagedPresetsAreNeverLost(t *testing.T) {
	d := t.TempDir()
	a := &App{dataDir: d}
	a.load()
	a.user = []Preset{{Name: "Mine"}}
	a.saveLocked()
	(&App{dataDir: d}).load() // a good start refreshes the .bak copy
	write(t, a.presetsPath(), `[{"name":"Mi`)

	b := &App{dataDir: d}
	b.load()
	if len(b.user) != 1 || b.user[0].Name != "Mine" || b.notice == "" {
		t.Fatalf("want the backup and a message, got %v %q", b.user, b.notice)
	}
	if m, _ := filepath.Glob(filepath.Join(d, "presets.json.damaged-*")); len(m) != 1 {
		t.Fatal("damaged file should be kept")
	}
	b.saveLocked()
	if !strings.Contains(read(t, b.presetsPath()), "Mine") {
		t.Fatal("restored presets should be saved again")
	}
}

func TestUnreadablePresetsAreNotOverwritten(t *testing.T) {
	d := t.TempDir()
	if err := os.Mkdir(filepath.Join(d, "presets.json"), 0755); err != nil { // can't be read as a file
		t.Fatal(err)
	}
	a := &App{dataDir: d}
	a.load()
	a.saveLocked()
	if !a.noSave[a.presetsPath()] || a.notice == "" || a.saveError != "" {
		t.Fatalf("want saving off with a message: %v %q %q", a.noSave, a.notice, a.saveError)
	}
}

func TestExistingAPOSettings(t *testing.T) {
	const theirs = "Preamp: -3 dB\r\nInclude: peace.txt"
	for _, keep := range []bool{true, false} {
		d := t.TempDir()
		cfg := filepath.Join(d, "config.txt")
		write(t, cfg, theirs)
		if checkLink(d) != linkTaken {
			t.Fatal("other settings must be asked about")
		}
		if err := link(d, keep); err != nil {
			t.Fatal(err)
		}
		got := read(t, cfg)
		if checkLink(d) != linkOK || strings.Contains(got, "peace.txt") != keep {
			t.Fatalf("keep=%v:\n%s", keep, got)
		}
		if err := link(d, true); err != nil || strings.Count(read(t, cfg), "Include: Tonebench.txt") != 1 {
			t.Fatal("linking twice must not add a second block")
		}
		if err := unlink(d); err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(read(t, cfg)); got != theirs {
			t.Fatalf("keep=%v: not restored:\n%q", keep, got)
		}
	}
}

func TestOldVersionConfigIsMigrated(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "config.txt"), "# Written by Tonebench 1.5.1 - edits here are overwritten.\nPreamp: -3.5 dB\n")
	write(t, filepath.Join(d, "config.before-tonebench.txt"), "Preamp: -1 dB\n")
	if checkLink(d) != linkFree {
		t.Fatal("our own old file isn't the user's settings")
	}
	if err := link(d, false); err != nil {
		t.Fatal(err)
	}
	if err := unlink(d); err != nil || read(t, filepath.Join(d, "config.txt")) != "Preamp: -1 dB\n" {
		t.Fatal("the original from before Tonebench should come back")
	}
}

func TestUTF16Config(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "config.txt"), "\xff\xfeP\x00r\x00e\x00a\x00m\x00p\x00:\x00 \x001\x00")
	if err := link(d, true); err != nil || !strings.HasPrefix(read(t, filepath.Join(d, "config.txt")), "Preamp: 1\r\n# >>>") {
		t.Fatal(read(t, filepath.Join(d, "config.txt")))
	}
}

func TestTakenConfigIsLeftAlone(t *testing.T) {
	d, apo := t.TempDir(), t.TempDir()
	write(t, filepath.Join(apo, "config.txt"), "Preamp: -9 dB")
	a := &App{dataDir: d, apo: APOInfo{Found: true, Writable: true, ConfigDir: apo}}
	a.load()
	a.applyLocked()
	if read(t, filepath.Join(apo, "config.txt")) != "Preamp: -9 dB" || a.apo.Link != linkTaken {
		t.Fatal("must not touch other settings without asking")
	}
	a.linkLocked(true)
	write(t, filepath.Join(apo, "config.txt"), "Include: peace.txt") // Peace takes over
	a.watchLink()
	if a.apo.Link != linkTaken {
		t.Fatal("should notice another program took over")
	}
}

func TestAPINeedsTheKey(t *testing.T) {
	a := &App{dataDir: t.TempDir()}
	a.load()
	h := a.routes("secret")
	for key, want := range map[string]int{"": 403, "wrong": 403, "secret": 200} {
		r := httptest.NewRequest("GET", "/api/state", nil)
		r.Header.Set("X-Token", key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("key %q: got %d", key, w.Code)
		}
	}
}

func TestTwoInstancesFindTheirOwnSession(t *testing.T) {
	a := &App{dataDir: t.TempDir()}
	a.load()
	srv := httptest.NewServer(a.routes("k1"))
	defer srv.Close()
	mine, other := t.TempDir(), t.TempDir()
	addr := strings.TrimPrefix(srv.URL, "http://")
	_ = writeSession(mine, "k1", addr)
	_ = writeSession(other, "someone-elses-key", addr)
	if !callRunning(mine, "/api/ping") || callRunning(other, "/api/ping") || callRunning(t.TempDir(), "/api/ping") {
		t.Fatal("only the owner's key may count as running")
	}
}

func TestNumberFormat(t *testing.T) {
	for v, want := range map[float64]string{math.Copysign(0, -1): "0", -0.001: "0", 100: "100", -3.456: "-3.46", 0.5: "0.5"} {
		if got := f(v); got != want {
			t.Errorf("f(%v) = %q, want %q", v, got, want)
		}
	}
}
