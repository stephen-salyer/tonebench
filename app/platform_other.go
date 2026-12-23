//go:build !windows

// Development stubs so the app can be run and tested off Windows.
// Set TONEBENCH_FAKE_APO to a folder that contains config/config.txt.
// TONEBENCH_FAKE_FG is a file holding the name of the "foreground" exe, for testing auto-switch.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
func installEngine() error     { return os.MkdirAll(fakePath("config"), 0755) }
func removeEngine() error      { return nil }
func restartAudio() error      { return nil }
func deviceAttached(id string) bool {
	_, err := os.Stat(fakePath("attached"))
	return err == nil
}
func attachDevice(id, dir string) error { return os.WriteFile(fakePath("attached"), nil, 0644) }
func currentDevice() Device {
	return Device{ID: "{fake}", Name: "Headphones (AirPods Pro)", Attached: deviceAttached("")}
}
func notInstalled() bool                      { return os.Getenv("TONEBENCH_FAKE_NEW") != "" }
func installSelf() error                      { return nil }
func grantConfigWrite(dir, sid string) error  { return nil }
func revokeConfigWrite(dir, sid string) error { return nil }
func lockPluginDir(dir string) error          { return nil }
func pluginDirOpen(dir string) bool           { return false }
func removeOrDefer(path string)               { _ = os.Remove(path) }
func runSetupElevated(device string) error {
	if os.Getenv("TONEBENCH_FAKE_APO") == "" {
		return errors.New("not on Windows")
	}
	time.Sleep(1200 * time.Millisecond)
	return runSetup("", device)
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
