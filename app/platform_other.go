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
)

func detectAPO() APOInfo {
	d := os.Getenv("TONEBENCH_FAKE_APO")
	if d == "" {
		return APOInfo{}
	}
	return APOInfo{Found: true, InstallDir: d, ConfigDir: filepath.Join(d, "config")}
}
func grantConfigWrite(dir, sid string) error  { return nil }
func revokeConfigWrite(dir, sid string) error { return nil }
func lockPluginDir(dir string) error          { return nil }
func pluginDirOpen(dir string) bool           { return false }
func removeOrDefer(path string)               { _ = os.Remove(path) }
func runSetupElevated() error {
	if os.Getenv("TONEBENCH_FAKE_APO") == "" {
		return errors.New("not on Windows")
	}
	return runSetup("")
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

func selfInstall(dataDir string, background, yes bool) bool { return false }
func uninstall(dataDir string, yes bool)                    {}
func claimInstance() bool                                   { return true }
func refreshInstallInfo()                                   {}
func requestQuit()                                          { os.Exit(0) }
