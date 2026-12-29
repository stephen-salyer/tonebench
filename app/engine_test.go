package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPlanAttach(t *testing.T) {
	const drv, drv2 = "{11111111-1111-1111-1111-111111111111}", "{22222222-2222-2222-2222-222222222222}"
	for name, c := range map[string]struct {
		fx               map[string]string
		exists, combined bool
		set              []string
		child            [2]string
		modes            int
		del              []string
	}{
		"plain device":       {map[string]string{}, true, false, []string{fxSFX, fxEFX}, [2]string{"", ""}, 2, nil},
		"no settings at all": {map[string]string{}, false, false, []string{fxTitle, fxLFX, fxGFX}, [2]string{"", ""}, 0, nil},
		"old driver":         {map[string]string{fxLFX: drv, fxGFX: drv2}, true, false, []string{fxLFX, fxGFX}, [2]string{drv, drv2}, 0, nil},
		"modern driver":      {map[string]string{fxSFX: drv, fxEFX: drv2, fxDisabled: ""}, true, false, []string{fxSFX, fxEFX}, [2]string{drv, drv2}, 2, []string{fxDisabled}},
		"mixed driver":       {map[string]string{fxLFX: drv, fxGFX: drv2, fxMFX: drv}, true, false, []string{fxSFX, fxEFX}, [2]string{drv, drv2}, 2, []string{fxLFX, fxGFX}},
		"combined bluetooth": {map[string]string{fxMFX: drv}, true, true, []string{fxSFX, fxMFX}, [2]string{"", drv}, 2, nil},
	} {
		p := planAttach(c.fx, c.exists, modesToTry(c.fx, c.exists, c.combined)[0])
		for _, s := range c.set {
			if p.Set[s] == "" {
				t.Errorf("%s: %s not set: %v", name, s, p.Set)
			}
		}
		if len(p.Set) != len(c.set) || !isAttached(p.Set) {
			t.Errorf("%s: set %v", name, p.Set)
		}
		if got := [2]string{p.Child["PreMixChild"], p.Child["PostMixChild"]}; got != c.child {
			t.Errorf("%s: the driver's own effects should keep running: %v", name, got)
		}
		if len(p.Modes) != c.modes || !reflect.DeepEqual(p.Delete, c.del) {
			t.Errorf("%s: modes %v delete %v", name, p.Modes, p.Delete)
		}
		for _, s := range fxSlots { // what an uninstall needs to put back
			want := c.fx[s]
			if want == "" {
				want = "!VALUE"
			}
			if !c.exists {
				want = "!KEY"
			}
			if p.Child[s] != want {
				t.Errorf("%s: original %s recorded as %q", name, s, p.Child[s])
			}
		}
	}
}

type fakeWeb struct {
	status int
	body   []byte
	err    error
}

func (f fakeWeb) RoundTrip(*http.Request) (*http.Response, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &http.Response{StatusCode: f.status, Body: io.NopCloser(bytes.NewReader(f.body))}, nil
}

func TestDownloadIsRefusedUnlessGenuine(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	for _, c := range []struct {
		web  fakeWeb
		want error
	}{
		{fakeWeb{status: 200, body: []byte("not the installer")}, errChecksum},
		{fakeWeb{status: 503}, errDownload},
		{fakeWeb{err: errors.New("offline")}, errDownload},
	} {
		http.DefaultTransport = c.web
		p := filepath.Join(t.TempDir(), "x.exe")
		if err := downloadEngine(p); err != c.want {
			t.Errorf("got %v, want %v", err, c.want)
		}
	}
}

func TestSetupErrorsSurviveTheHelper(t *testing.T) {
	for _, e := range []setupError{errDownload, errChecksum, errEngine, errDevice, errUnsupported} {
		if got := setupError(exitCode(fmt.Errorf("x: %w", e))); got != e || !strings.HasSuffix(got.Error(), ".") {
			t.Errorf("%d came back as %d", e, got)
		}
	}
	if exitCode(nil) != 0 || exitCode(errors.New("x")) != int(errSetupOther) {
		t.Error("exit codes")
	}
}

func TestStockConfigIsNotAskedAbout(t *testing.T) {
	d := t.TempDir()
	stock := "Preamp: -6 dB\r\nInclude: example.txt\r\nGraphicEQ: 25 0; 40 0; 63 0; 16000 0\r\n"
	write(t, filepath.Join(d, "config.txt"), stock)
	if checkLink(d) != linkFree {
		t.Fatal("the example Equalizer APO comes with isn't the user's")
	}
	if link(d, false) != nil || strings.Contains(read(t, filepath.Join(d, "config.txt")), "example.txt") {
		t.Fatal("example should not run")
	}
	if unlink(d) != nil || strings.TrimSpace(read(t, filepath.Join(d, "config.txt"))) != strings.TrimSpace(stock) {
		t.Fatal("example should come back")
	}
	write(t, filepath.Join(d, "config.txt"), strings.Replace(stock, "63 0", "63 3", 1))
	if checkLink(d) != linkTaken {
		t.Fatal("a changed example is the user's")
	}
}

func TestNothingWrittenBeforeInstall(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.txt")
	if err := os.WriteFile(cfg, nil, 0644); err != nil {
		t.Fatal(err)
	}
	a := &App{dataDir: t.TempDir(), install: true, apo: APOInfo{Found: true, Writable: true, ConfigDir: dir}}
	a.state.Enabled = true
	a.applyLocked()
	if _, err := os.Stat(filepath.Join(dir, includeFile)); err == nil || checkLink(dir) == linkOK {
		t.Fatal("changed Equalizer APO's config before Install was clicked")
	}
	a.install = false
	a.applyLocked()
	if checkLink(dir) != linkOK {
		t.Fatal("not linked after installing")
	}
}

func TestWhatToAsk(t *testing.T) {
	usb := Device{ID: "usb", Name: "Headset"}
	hdmi := Device{ID: "hdmi", Name: "Monitor"}
	sonar := Device{ID: "sonar", Name: "Sonar - Gaming", Virtual: true}
	now := func(d Device) Device { d.Current = true; return d }
	on := func(d Device) Device { d.Attached = true; return d }
	for _, c := range []struct {
		name string
		devs []Device
		kind string
		id   string
	}{
		{"nothing connected", nil, "", ""},
		{"plain headset", []Device{now(usb), hdmi}, "on", "usb"},
		{"plain headset, on", []Device{on(now(usb)), hdmi}, "", ""},
		{"another device is on, but not this one", []Device{now(usb), on(hdmi)}, "on", "usb"},
		{"program in front of one headset", []Device{now(sonar), usb}, "on", "usb"},
		{"program, headset on", []Device{now(sonar), on(usb), hdmi}, "", ""},
		{"program, two real devices", []Device{now(sonar), usb, hdmi}, "choose", "sonar"},
		{"program, only its own device on", []Device{on(now(sonar)), usb, hdmi}, "", ""},
		{"both on", []Device{on(now(sonar)), on(usb)}, "double", "sonar"},
		{"only a virtual device", []Device{now(sonar)}, "on", "sonar"},
	} {
		got := whatToAsk(c.devs, func(string) bool { return false })
		if (got == nil) != (c.kind == "") || got != nil && (got.Kind != c.kind || got.Device.ID != c.id) {
			t.Errorf("%s: got %+v", c.name, got)
		}
	}
	if got := whatToAsk([]Device{now(usb)}, func(id string) bool { return id == "usb" }); got == nil || got.Kind != "lost" {
		t.Errorf("turned off by an update: got %+v", got)
	}
}

func TestSetupNeverDoublesUp(t *testing.T) {
	a := &App{devices: []Device{{ID: "sonar", Virtual: true, Current: true}, {ID: "usb", Attached: true}}}
	a.device = a.devices[0]
	if id := a.setupDeviceLocked(); id != "usb" {
		t.Errorf("would set up %q", id)
	}
	a.devices = []Device{{ID: "usb", Current: true}}
	a.device, a.state.SkipDevices = a.devices[0], []string{"usb"}
	if id := a.setupDeviceLocked(); id != "" {
		t.Errorf("turned on a device the user turned off: %q", id)
	}
}

// Repairing starts from what the driver had, not from what Equalizer APO wrote.
func TestOriginalFx(t *testing.T) {
	before := map[string]string{fxSFX: "{driver-sfx}", fxMFX: "{driver-mfx}", "other": "x"}
	p := planAttach(before, true, modeSFXEFX)
	after := map[string]string{"other": "x", fxMFX: "{driver-mfx}"}
	for k, v := range p.Set {
		after[k] = v
	}
	got, exists := originalFx(after, p.Child)
	if !exists || got[fxSFX] != "{driver-sfx}" || got[fxMFX] != "{driver-mfx}" || got[fxEFX] != "" || got["other"] != "x" {
		t.Fatalf("got %v %v", got, exists)
	}
	if _, exists := originalFx(map[string]string{fxLFX: apoPreMix}, planAttach(nil, false, modeLFXGFX).Child); exists {
		t.Fatal("a device without settings of its own")
	}
}
