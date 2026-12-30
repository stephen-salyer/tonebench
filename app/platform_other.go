//go:build !windows

// Development stubs so the app can be run and tested off Windows.
// Set TONEBENCH_FAKE_APO to a folder that contains config/config.txt.
// TONEBENCH_FAKE_FG is a file holding the name of the "foreground" exe, for testing auto-switch.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func detectAPO() APOInfo {
	d := os.Getenv("TONEBENCH_FAKE_APO")
	if d == "" {
		return APOInfo{}
	}
	if _, err := os.Stat(filepath.Join(d, "config")); err != nil {
		return APOInfo{}
	}
	return APOInfo{Found: true, InstallDir: d, ConfigDir: filepath.Join(d, "config")}
}

// A pretend engine and headphones.
func fakePath(n string) string { return filepath.Join(os.Getenv("TONEBENCH_FAKE_APO"), n) }
func unsupportedPC() bool      { return false }
func installEngine() error {
	_ = os.Remove(fakePath("Configurator.exe"))
	return os.MkdirAll(fakePath("config"), 0755)
}
func removeEngine() error { return nil }
func restartAudio() error { return nil }

// Devices come from devices.json in the fake folder, or are one pair of AirPods.
func playbackDevices() []Device {
	devs := []Device{{ID: "{fake}", Name: "Headphones (AirPods Pro)", Current: true}}
	if b, err := os.ReadFile(fakePath("devices.json")); err == nil {
		devs = nil
		_ = json.Unmarshal(b, &devs)
	}
	for i := range devs {
		devs[i].Attached = devs[i].Attached || deviceAttached(devs[i].ID)
	}
	return devs
}
func deviceAttached(id string) bool {
	b, _ := os.ReadFile(fakePath("attached"))
	return strings.Contains(string(b), id)
}
func attachDevice(id, dir string) error {
	b, _ := os.ReadFile(fakePath("attached"))
	if err := os.WriteFile(fakePath("attached"), append(b, id...), 0644); err != nil {
		return err
	}
	if os.Getenv("TONEBENCH_FAKE_UNSURE") != "" {
		return unconfirmed
	}
	return nil
}
func detachDevice(id string) error {
	b, _ := os.ReadFile(fakePath("attached"))
	return os.WriteFile(fakePath("attached"), []byte(strings.ReplaceAll(string(b), id, "")), 0644)
}
func oldEngine(dir string) bool               { _, err := os.Stat(fakePath("Configurator.exe")); return err == nil }
func setupLog(dir string) string              { return filepath.Join(dir, "Tonebench-setup.log") }
func bootTime() int64                         { return 0 }
func runDetachElevated(device string) error   { return detachDevice(device) }
func notInstalled() bool                      { return os.Getenv("TONEBENCH_FAKE_NEW") != "" }
func installSelf() error                      { return nil }
func grantConfigWrite(dir, sid string) error  { return nil }
func revokeConfigWrite(dir, sid string) error { return nil }
func lockPluginDir(dir string) error          { return nil }
func pluginDirOpen(dir string) bool           { return false }
func removeOrDefer(path string)               { _ = os.Remove(path) }
func runSetupElevated(device string, repair bool) error {
	if os.Getenv("TONEBENCH_FAKE_APO") == "" {
		return errors.New("not on Windows")
	}
	time.Sleep(1200 * time.Millisecond)
	return runSetup("", device, repair)
}
func openDeviceSelector(string) error { return errors.New("only available on Windows") }
func initUI(url, dataDir string)      {}
func showUI()                         { fmt.Println("showUI") }
func closeUI()                        {}
func closeWindows()                   {}
func allowForeground()                {}
func showError(msg string)            { fmt.Fprintln(os.Stderr, msg) }
func userDataDir() string {
	if d := os.Getenv("TONEBENCH_DATA"); d != "" {
		return d
	}
	d, _ := os.UserConfigDir()
	return filepath.Join(d, appName)
}
func runTray(a *App) { select {} }

var fakeAutostart bool

func autostartEnabled() bool     { return fakeAutostart }
func setAutostart(on bool) error { fakeAutostart = on; return nil }
func foregroundApp() FgApp {
	b, _ := os.ReadFile(os.Getenv("TONEBENCH_FAKE_FG"))
	return FgApp{Exe: string(b)}
}
func runningApps() []RunningApp {
	return []RunningApp{{"chrome.exe", "YouTube - Google Chrome"}, {"Discord.exe", "#general | Friends - Discord"}, {"Overwatch.exe", "Overwatch"}, {"Spotify.exe", "Spotify Premium"}}
}

func selfInstall(dataDir string, background bool) bool { return false }
func uninstall(dataDir string, yes bool)               {}
func claimInstance() bool                              { return true }
func refreshInstallInfo()                              {}
func requestQuit()                                     { os.Exit(0) }

func setMixStart(bool) error { return nil }

// startMixer pretends: it reports the programs in sounding.json.
func startMixer() (io.WriteCloser, io.Reader, func() error, error) {
	in, w := io.Pipe()
	r, out := io.Pipe()
	go func() {
		b, _ := os.ReadFile(fakePath("sounding.json"))
		_, _ = out.Write(append(b, '\n'))
	}()
	go func() {
		f, _ := os.Create(fakePath("mixer.txt"))
		_, _ = io.Copy(f, in)
		_ = out.Close()
	}()
	return w, r, func() error { return nil }, nil
}

func init() {
	if u := os.Getenv("TONEBENCH_FAKE_UPDATES"); u != "" {
		releasesURL, downloadPrefix = u, "http://127.0.0.1"
	}
}
func runUpdate([]byte) error { return nil }
func cleanUpdate()           {}
