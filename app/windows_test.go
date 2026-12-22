//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"
)

func TestCurrentSID(t *testing.T) {
	sid, err := currentSID()
	if err != nil || !sidRe.MatchString(sid) {
		t.Fatalf("%q %v", sid, err)
	}
	for _, bad := range []string{"", "S-1-1", "S-1-5-32-545 /grant Everyone:F", "Everyone"} {
		if grantConfigWrite(t.TempDir(), bad) == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestRegistryRoundTrip(t *testing.T) {
	const key = `Software\TonebenchTest`
	defer procRegDeleteTreeW.Call(hkeyCurrentUser, uintptr(unsafe.Pointer(u16(key))))
	if err := regSet(key+`\Sub`, "Text", `"C:\Ünï côde\x.exe" --background`); err != nil {
		t.Fatal(err)
	}
	if got := regString(hkeyCurrentUser, key+`\Sub`, "Text"); got != `"C:\Ünï côde\x.exe" --background` {
		t.Fatalf("got %q", got)
	}
	if err := regSet(key, "Number", uint32(1)); err != nil {
		t.Fatal(err)
	}
}

func TestAutostart(t *testing.T) {
	was := autostartEnabled()
	defer func() { _ = setAutostart(was) }()
	for _, on := range []bool{true, false} {
		if err := setAutostart(on); err != nil || autostartEnabled() != on {
			t.Fatalf("on=%v: %v", on, err)
		}
	}
}

func TestOnlyOneInstance(t *testing.T) {
	if !claimInstance() || claimInstance() {
		t.Fatal("the second claim must fail")
	}
}

func TestSaveReplacesExistingFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.json")
	for _, v := range []string{"one", "two"} {
		if err := saveJSON(p, v); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ := os.ReadFile(p); string(b) != `"two"` {
		t.Fatalf("%s", b)
	}
}

// Wine's icacls does nothing, so this one only means something on real Windows.
func TestConfigPermissions(t *testing.T) {
	if os.Getenv("CI") == "" {
		t.Skip("runs on the Windows build server")
	}
	dir, sid := t.TempDir(), ""
	sid, _ = currentSID()
	_ = icacls(dir, "/grant", "*"+usersSID+":(OI)(CI)M") // what 1.x did
	if err := grantConfigWrite(dir, sid); err != nil {
		t.Fatal(err)
	}
	out, _ := exec.Command("icacls", dir, "/findsid", "*"+usersSID).CombinedOutput()
	list, _ := exec.Command("icacls", dir).CombinedOutput()
	for _, l := range strings.Split(string(list), "\n") {
		if strings.Contains(l, `BUILTIN\Users`) && strings.Contains(l, "(M)") && !strings.Contains(l, "(I)") {
			t.Fatalf("other users can still write: %s\n%s", l, out)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "x"), nil, 0644); err != nil {
		t.Fatal("the current user should be able to write:", err)
	}
	if err := revokeConfigWrite(dir, sid); err != nil {
		t.Fatal(err)
	}
}
