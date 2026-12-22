//go:build !windows

package main

import "testing"

func TestAutoSwitch(t *testing.T) {
	a := &App{dataDir: t.TempDir()}
	a.load()
	a.state.Active = "Flat"
	a.autoSwitchTick(FgApp{Exe: "overwatch.exe"})
	if a.state.Active != "Overwatch" {
		t.Fatalf("want Overwatch, got %q", a.state.Active)
	}
	// no rule, no fallback: stays
	a.autoSwitchTick(FgApp{Exe: "chrome.exe"})
	if a.state.Active != "Overwatch" {
		t.Fatal("should stay")
	}
	// fallback
	a.state.Fallback = "Flat"
	a.autoSwitchTick(FgApp{Exe: "notepad.exe"})
	if a.state.Active != "Flat" {
		t.Fatal("fallback not applied")
	}
	// own window ignored
	a.autoSwitchTick(FgApp{Exe: "msedge.exe", Title: "Tonebench", Own: true})
	if a.state.Active != "Flat" || a.lastFgKey != "notepad.exe" {
		t.Fatal("own window should be ignored")
	}
	// title fallback when exe unreadable (anti-cheat protected game)
	a.autoSwitchTick(FgApp{Title: "League of Legends (TM) Client"})
	if a.state.Active != "League of Legends" {
		t.Fatalf("title match failed: %q", a.state.Active)
	}
	// unsaved edits pause switching
	a.state.Active = ""
	a.autoSwitchTick(FgApp{Exe: "Discord.exe"})
	if a.state.Active != "" || a.autoReason == "" {
		t.Fatal("should pause on unsaved edits")
	}
	// disabled
	a.state.Active = "Flat"
	a.setAutoSwitch(false)
	a.autoSwitchTick(FgApp{Exe: "Discord.exe"})
	if a.state.Active != "Flat" {
		t.Fatal("should not switch when off")
	}
	if fakeAutostart || a.state.Welcomed {
		t.Fatal("start with Windows must wait for the first-run question")
	}
}
