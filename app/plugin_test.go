//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginInstall(t *testing.T) {
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "config"), 0755)
	t.Setenv("TONEBENCH_FAKE_APO", d)
	pdir := filepath.Join(d, "VSTPlugins", appName)
	os.MkdirAll(pdir, 0755)
	// v1.0-1.2 layout: identical DLL under the old name -> kept, nothing rewritten
	old := filepath.Join(pdir, "TonebenchDynamics.dll")
	os.WriteFile(old, pluginDLL, 0644)
	if err := runSetup("", "", false); err != nil {
		t.Fatal(err)
	}
	if installedPlugin(detectAPO()) != old {
		t.Fatal("should reuse identical old-name plugin")
	}
	// older, different build -> new hashed file, old removed
	os.WriteFile(old, []byte("old build"), 0644)
	if err := runSetup("", "", false); err != nil {
		t.Fatal(err)
	}
	got := installedPlugin(detectAPO())
	if !strings.Contains(got, "TonebenchDynamics-") {
		t.Fatalf("expected hashed name, got %q", got)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old build should be removed")
	}
	a := &App{dataDir: t.TempDir()}
	a.load()
	a.refreshAPO()
	a.state.Sound.Dyn.On = true
	if cfg := buildConfig(a.state, a.apo, false); !strings.Contains(cfg, got) {
		t.Fatal("config should reference installed plugin:\n" + cfg)
	}
}
