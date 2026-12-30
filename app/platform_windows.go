//go:build windows

package main

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	advapi32 = syscall.NewLazyDLL("advapi32.dll")
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")

	procRegGetValueW       = advapi32.NewProc("RegGetValueW")
	procRegSetKeyValueW    = advapi32.NewProc("RegSetKeyValueW")
	procRegDeleteKeyValueW = advapi32.NewProc("RegDeleteKeyValueW")
	procRegDeleteTreeW     = advapi32.NewProc("RegDeleteTreeW")

	procMessageBoxW              = user32.NewProc("MessageBoxW")
	procRegisterHotKey           = user32.NewProc("RegisterHotKey")
	procGetMessageW              = user32.NewProc("GetMessageW")
	procTranslateMessage         = user32.NewProc("TranslateMessage")
	procDispatchMessageW         = user32.NewProc("DispatchMessageW")
	procPostMessageW             = user32.NewProc("PostMessageW")
	procPostQuitMessage          = user32.NewProc("PostQuitMessage")
	procMessageBeep              = user32.NewProc("MessageBeep")
	procRegisterClassExW         = user32.NewProc("RegisterClassExW")
	procCreateWindowExW          = user32.NewProc("CreateWindowExW")
	procDefWindowProcW           = user32.NewProc("DefWindowProcW")
	procLoadImageW               = user32.NewProc("LoadImageW")
	procGetSystemMetrics         = user32.NewProc("GetSystemMetrics")
	procCreatePopupMenu          = user32.NewProc("CreatePopupMenu")
	procAppendMenuW              = user32.NewProc("AppendMenuW")
	procTrackPopupMenu           = user32.NewProc("TrackPopupMenu")
	procDestroyMenu              = user32.NewProc("DestroyMenu")
	procGetCursorPos             = user32.NewProc("GetCursorPos")
	procSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	procShowWindow               = user32.NewProc("ShowWindow")
	procIsIconic                 = user32.NewProc("IsIconic")
	procAllowSetForegroundWindow = user32.NewProc("AllowSetForegroundWindow")
	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	procGetWindowTextW           = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW     = user32.NewProc("GetWindowTextLengthW")
	procEnumWindows              = user32.NewProc("EnumWindows")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procGetWindow                = user32.NewProc("GetWindow")
	procGetWindowLongPtrW        = user32.NewProc("GetWindowLongPtrW")
	procRegisterWindowMessageW   = user32.NewProc("RegisterWindowMessageW")

	procGetModuleHandleW           = kernel32.NewProc("GetModuleHandleW")
	procOpenProcess                = kernel32.NewProc("OpenProcess")
	procQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
	procCloseHandle                = kernel32.NewProc("CloseHandle")
	procCreateMutexW               = kernel32.NewProc("CreateMutexW")
	procMoveFileExW                = kernel32.NewProc("MoveFileExW")

	procShellNotifyIconW = shell32.NewProc("Shell_NotifyIconW")
)

const (
	hkeyCurrentUser  = 0x80000001
	hkeyLocalMachine = 0x80000002
	rrfRtRegSz       = 0x00000002 // also covers REG_EXPAND_SZ, which comes back expanded
	createNoWindow   = 0x08000000
	runKey           = `Software\Microsoft\Windows\CurrentVersion\Run`
)

func u16(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

func hidden(cmd *exec.Cmd) *exec.Cmd {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return cmd
}

// ---------- registry ----------

func regString(root uintptr, subkey, value string) string {
	sk, vn := u16(subkey), u16(value)
	var size uint32
	r, _, _ := procRegGetValueW.Call(root, uintptr(unsafe.Pointer(sk)), uintptr(unsafe.Pointer(vn)),
		rrfRtRegSz, 0, 0, uintptr(unsafe.Pointer(&size)))
	if r != 0 || size == 0 {
		return ""
	}
	buf := make([]uint16, size/2+1)
	r, _, _ = procRegGetValueW.Call(root, uintptr(unsafe.Pointer(sk)), uintptr(unsafe.Pointer(vn)),
		rrfRtRegSz, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r != 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

// regSet writes a string or DWORD value for the current user, creating the key.
func regSet(subkey, value string, v any) error {
	typ, data := uintptr(1) /*REG_SZ*/, []uint16(nil)
	switch v := v.(type) {
	case string:
		d, err := syscall.UTF16FromString(v)
		if err != nil {
			return err
		}
		data = d
	case uint32:
		typ, data = 4 /*REG_DWORD*/, []uint16{uint16(v), uint16(v >> 16)}
	}
	r, _, _ := procRegSetKeyValueW.Call(hkeyCurrentUser, uintptr(unsafe.Pointer(u16(subkey))), uintptr(unsafe.Pointer(u16(value))),
		typ, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)*2))
	if r != 0 {
		return fmt.Errorf("registry error %d", r)
	}
	return nil
}

func installedExe() string { return filepath.Join(installDir(), "Tonebench.exe") }

// notInstalled: started from a download, with no installed copy to update.
func notInstalled() bool {
	_, err := os.Stat(installedExe())
	return os.Getenv("LOCALAPPDATA") != "" && err != nil
}

// installSelf copies this exe to the user's programs folder and lists it in the
// Start menu and Windows Settings. The running copy carries on until it is closed.
func installSelf() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(installDir(), 0755); err != nil {
		return err
	}
	if err := copyFile(exe, installedExe()); err != nil {
		return err
	}
	createShortcut(installedExe())
	refreshInstallInfo()
	return nil
}

func autostartCommand() string {
	exe := installedExe()
	return `"` + exe + `" --background`
}

func autostartEnabled() bool {
	return strings.EqualFold(regString(hkeyCurrentUser, runKey, appName), autostartCommand())
}

func setAutostart(on bool) error {
	if !on {
		r, _, _ := procRegDeleteKeyValueW.Call(hkeyCurrentUser, uintptr(unsafe.Pointer(u16(runKey))), uintptr(unsafe.Pointer(u16(appName))))
		if r != 0 && r != 2 { // 2 = not found
			return fmt.Errorf("registry error %d", r)
		}
		return nil
	}
	return regSet(runKey, appName, autostartCommand())
}

// setMixStart keeps Tonebench starting with Windows while the mix is in use, apart
// from the user's own choice for that.
func setMixStart(on bool) error {
	const name = appName + " Mix"
	if on {
		return regSet(runKey, name, autostartCommand())
	}
	r, _, _ := procRegDeleteKeyValueW.Call(hkeyCurrentUser, uintptr(unsafe.Pointer(u16(runKey))), uintptr(unsafe.Pointer(u16(name))))
	if r != 0 && r != 2 {
		return fmt.Errorf("registry error %d", r)
	}
	return nil
}

//go:embed assets/TonebenchMixer.exe
var mixerExe []byte

// startMixer runs the mixer from a file next to Tonebench, one name for each build
// so that an update never has to replace one that is running.
func startMixer() (io.WriteCloser, io.Reader, func() error, error) {
	h := sha256.Sum256(mixerExe)
	name := "TonebenchMixer-" + hex.EncodeToString(h[:4]) + ".exe"
	path := filepath.Join(installDir(), name)
	if b, err := os.ReadFile(path); err != nil || !bytes.Equal(b, mixerExe) {
		if err := os.WriteFile(path, mixerExe, 0755); err != nil {
			return nil, nil, nil, err
		}
	}
	if old, err := filepath.Glob(filepath.Join(installDir(), "TonebenchMixer-*.exe")); err == nil {
		for _, p := range old {
			if !strings.EqualFold(filepath.Base(p), name) {
				_ = os.Remove(p)
			}
		}
	}
	cmd := hidden(exec.Command(path))
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	cmd.Stderr = log.Writer()
	return in, out, cmd.Wait, cmd.Start()
}

// ---------- Equalizer APO ----------

func detectAPO() APOInfo {
	install := regString(hkeyLocalMachine, `SOFTWARE\EqualizerAPO`, "InstallPath")
	config := regString(hkeyLocalMachine, `SOFTWARE\EqualizerAPO`, "ConfigPath")
	if install == "" {
		for _, c := range []string{os.Getenv("ProgramFiles"), `C:\Program Files`} {
			p := filepath.Join(c, "EqualizerAPO")
			if _, err := os.Stat(filepath.Join(p, "config")); err == nil {
				install = p
				break
			}
		}
	}
	if install == "" {
		return APOInfo{}
	}
	if config == "" {
		config = filepath.Join(install, "config")
	}
	if _, err := os.Stat(config); err != nil {
		return APOInfo{}
	}
	return APOInfo{Found: true, InstallDir: install, ConfigDir: config}
}

var sidRe = regexp.MustCompile(`^S-1-[0-9]+(-[0-9]+)+$`)

const usersSID = "S-1-5-32-545" // the local "Users" group, in any Windows language

func currentSID() (string, error) {
	t, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return "", err
	}
	defer t.Close()
	u, err := t.GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String()
}

func icacls(args ...string) error {
	out, err := hidden(exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "icacls.exe"), args...)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, out)
	}
	return nil
}

// grantConfigWrite lets one user change Equalizer APO's config without admin.
// Other users go back to reading.
func grantConfigWrite(dir, sid string) error {
	if !sidRe.MatchString(sid) {
		return errors.New("no valid user to give access to")
	}
	// Equalizer APO's installer lets every user write here. Uninstalling puts that back.
	if err := icacls(dir, "/grant:r", "*"+usersSID+":(OI)(CI)RX"); err != nil {
		return err
	}
	return icacls(dir, "/grant", "*"+sid+":(OI)(CI)M")
}

func revokeConfigWrite(dir, sid string) error {
	if !sidRe.MatchString(sid) {
		return errors.New("no valid user")
	}
	if err := icacls(dir, "/remove:g", "*"+sid); err != nil {
		return err
	}
	return icacls(dir, "/grant:r", "*"+usersSID+":(OI)(CI)F") // Equalizer APO's own default
}

// lockPluginDir removes write access that versions 1.0 and 1.1 gave to all users.
func lockPluginDir(dir string) error { return icacls(dir, "/remove:g", "*"+usersSID) }

// pluginDirOpen: can someone who isn't an admin write there? An admin always can,
// so when Tonebench itself runs as one, the test would mean nothing.
func pluginDirOpen(dir string) bool { return !isElevated() && dirWritable(dir) }

func isElevated() bool {
	t, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return false
	}
	defer t.Close()
	var on, n uint32
	err = syscall.GetTokenInformation(t, 20 /*TokenElevation*/, (*byte)(unsafe.Pointer(&on)), 4, &n)
	return err == nil && on != 0
}

// removeOrDefer deletes a file, or leaves it for Windows to delete at the next
// restart if the audio service still has it open.
func removeOrDefer(path string) {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		procMoveFileExW.Call(uintptr(unsafe.Pointer(u16(path))), 0, 4 /*MOVEFILE_DELAY_UNTIL_REBOOT*/)
	}
}

func runSetupElevated(device string, repair bool) error {
	if repair && device != "" {
		device += " repair"
	}
	return runElevated("--setup", device)
}

func runDetachElevated(device string) error { return runElevated("--detach", device) }

// runElevated runs this exe again through a Windows admin prompt and waits. The
// current user's SID goes along, because the admin who approves may be someone else.
func runElevated(mode, extra string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	sid, err := currentSID()
	if err != nil {
		return err
	}
	ps := `$p = Start-Process -FilePath $env:TB_EXE -ArgumentList $env:TB_ARGS -Verb RunAs -Wait -PassThru; exit $p.ExitCode`
	cmd := hidden(exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", ps))
	cmd.Env = append(os.Environ(), "TB_EXE="+exe, "TB_ARGS="+strings.TrimSpace(mode+" "+sid+" "+extra))
	out, err := cmd.CombinedOutput()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return setupError(ee.ExitCode())
		}
		return fmt.Errorf("%v %s", err, out)
	}
	return nil
}

func openDeviceSelector(installDir string) error {
	exe := filepath.Join(installDir, "DeviceSelector.exe")
	if _, err := os.Stat(exe); err != nil {
		return errors.New("Equalizer APO on this PC is an older version. Run setup to update it.")
	}
	cmd := hidden(exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", `Start-Process -FilePath $env:TB_EXE -WorkingDirectory $env:TB_DIR`))
	// It only finds its own files when started from its own folder.
	cmd.Env = append(os.Environ(), "TB_EXE="+exe, "TB_DIR="+installDir)
	return cmd.Start()
}

// ---------- the app window (Edge in app mode) ----------

var ui struct {
	mu      sync.Mutex
	url     string
	dataDir string
	cmd     *exec.Cmd
	running bool
	opening bool
}

func initUI(url, dataDir string) { ui.url, ui.dataDir = url, dataDir }

func findEdge() string {
	for _, c := range []string{
		filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`),
		filepath.Join(os.Getenv("ProgramFiles"), `Microsoft\Edge\Application\msedge.exe`),
		filepath.Join(os.Getenv("LOCALAPPDATA"), `Microsoft\Edge\Application\msedge.exe`),
	} {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

var (
	ownMu  sync.Mutex
	ownOut []uintptr
)

// Edge windows showing Tonebench. The title is matched exactly so that an
// ordinary browser tab that merely mentions Tonebench is never touched.
var ownCB = syscall.NewCallback(func(h, _ uintptr) uintptr {
	if v, _, _ := procIsWindowVisible.Call(h); v != 0 && windowTitle(h) == appName &&
		strings.EqualFold(processExe(windowPid(h)), "msedge.exe") {
		ownOut = append(ownOut, h)
	}
	return 1
})

func ownWindows() []uintptr {
	ownMu.Lock()
	defer ownMu.Unlock()
	ownOut = nil
	procEnumWindows.Call(ownCB, 0)
	return ownOut
}

// closeWindows closes every Tonebench window and waits briefly for them to go.
func closeWindows() {
	for i := 0; i < 20; i++ {
		ws := ownWindows()
		if len(ws) == 0 {
			return
		}
		if i == 0 {
			for _, h := range ws {
				procPostMessageW.Call(h, 0x0010 /*WM_CLOSE*/, 0, 0)
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// allowForeground lets the running Tonebench bring its window to the front on
// behalf of this process, which the user just started.
func allowForeground() { procAllowSetForegroundWindow.Call(0xFFFFFFFF /*ASFW_ANY*/) }

// showUI brings the window to the front, opening it only if there is none.
// Whether one is open is decided by looking for the window itself: the Edge
// process we start may hand over to another one and exit while it stays open.
func showUI() {
	ui.mu.Lock()
	defer ui.mu.Unlock()
	if ws := ownWindows(); len(ws) > 0 {
		if r, _, _ := procIsIconic.Call(ws[0]); r != 0 {
			procShowWindow.Call(ws[0], 9) // SW_RESTORE
		}
		procSetForegroundWindow.Call(ws[0])
		for _, h := range ws[1:] {
			procPostMessageW.Call(h, 0x0010 /*WM_CLOSE*/, 0, 0)
		}
		return
	}
	if ui.opening {
		return // one is on its way (double-clicked tray icon, slow first start)
	}
	edge := findEdge()
	if edge == "" {
		_ = hidden(exec.Command("rundll32", "url.dll,FileProtocolHandler", ui.url)).Start()
		return
	}
	cmd := exec.Command(edge,
		"--app="+ui.url,
		"--user-data-dir="+filepath.Join(ui.dataDir, "webview"),
		"--window-size=1280,860",
		"--no-first-run", "--no-default-browser-check",
		"--disable-background-timer-throttling",
		"--disable-renderer-backgrounding",
		"--disable-backgrounding-occluded-windows",
		"--disable-features=Translate,msEdgeSidebarV2,msHubApps",
	)
	if err := cmd.Start(); err != nil {
		log.Println("edge launch failed:", err)
		return
	}
	ui.cmd, ui.running, ui.opening = cmd, true, true
	go func() {
		for i := 0; i < 40 && len(ownWindows()) == 0; i++ {
			time.Sleep(250 * time.Millisecond)
		}
		ui.mu.Lock()
		ui.opening = false
		ui.mu.Unlock()
	}()
	go func() {
		_ = cmd.Wait()
		ui.mu.Lock()
		if ui.cmd == cmd {
			ui.running = false
		}
		ui.mu.Unlock()
	}()
}

func closeUI() {
	closeWindows()
	ui.mu.Lock()
	defer ui.mu.Unlock()
	if ui.running && ui.cmd != nil && ui.cmd.Process != nil {
		_ = ui.cmd.Process.Kill()
	}
}

func askYesNo(msg string) bool {
	r, _, _ := procMessageBoxW.Call(0, uintptr(unsafe.Pointer(u16(msg))), uintptr(unsafe.Pointer(u16(appName))), 0x4|0x20|0x10000 /*YESNO|QUESTION|SETFOREGROUND*/)
	return r == 6
}

func showInfo(msg string) {
	procMessageBoxW.Call(0, uintptr(unsafe.Pointer(u16(msg))), uintptr(unsafe.Pointer(u16(appName))), 0x40|0x10000)
}

func showError(msg string) {
	procMessageBoxW.Call(0, uintptr(unsafe.Pointer(u16(msg))), uintptr(unsafe.Pointer(u16(appName))), 0x10)
}

func userDataDir() string {
	if d := os.Getenv("APPDATA"); d != "" {
		return filepath.Join(d, appName)
	}
	d, _ := os.UserConfigDir()
	return filepath.Join(d, appName)
}

// ---------- which program is in front ----------

func processExe(pid uint32) string {
	h, _, _ := procOpenProcess.Call(0x1000 /*PROCESS_QUERY_LIMITED_INFORMATION*/, 0, uintptr(pid))
	if h == 0 {
		return ""
	}
	defer procCloseHandle.Call(h)
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	if r, _, _ := procQueryFullProcessImageNameW.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size))); r == 0 {
		return ""
	}
	return filepath.Base(syscall.UTF16ToString(buf[:size]))
}

func windowTitle(h uintptr) string {
	n, _, _ := procGetWindowTextLengthW.Call(h)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	procGetWindowTextW.Call(h, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return syscall.UTF16ToString(buf)
}

func windowPid(h uintptr) uint32 {
	var pid uint32
	procGetWindowThreadProcessId.Call(h, uintptr(unsafe.Pointer(&pid)))
	return pid
}

func foregroundApp() FgApp {
	h, _, _ := procGetForegroundWindow.Call()
	if h == 0 {
		return FgApp{}
	}
	fg := FgApp{Title: windowTitle(h), Exe: processExe(windowPid(h))}
	if fg.Title == appName && strings.EqualFold(fg.Exe, "msedge.exe") {
		fg.Own = true
	}
	return fg
}

var enumMu sync.Mutex
var enumOut map[string]RunningApp
var enumCB = syscall.NewCallback(func(h, _ uintptr) uintptr {
	if v, _, _ := procIsWindowVisible.Call(h); v == 0 {
		return 1
	}
	if owner, _, _ := procGetWindow.Call(h, 4 /*GW_OWNER*/); owner != 0 {
		return 1
	}
	gwlExStyle := -20
	ex, _, _ := procGetWindowLongPtrW.Call(h, uintptr(gwlExStyle))
	if ex&0x80 != 0 { // WS_EX_TOOLWINDOW
		return 1
	}
	title := windowTitle(h)
	if title == "" || title == appName || title == "Program Manager" {
		return 1
	}
	exe := processExe(windowPid(h))
	if exe == "" || strings.EqualFold(exe, "TextInputHost.exe") || strings.EqualFold(exe, "ApplicationFrameHost.exe") {
		return 1
	}
	k := strings.ToLower(exe)
	if _, ok := enumOut[k]; !ok {
		enumOut[k] = RunningApp{Exe: exe, Title: title}
	}
	return 1
})

func runningApps() []RunningApp {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumOut = map[string]RunningApp{}
	procEnumWindows.Call(enumCB, 0)
	out := make([]RunningApp, 0, len(enumOut))
	for _, v := range enumOut {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Exe) < strings.ToLower(out[j].Exe) })
	return out
}

// ---------- tray icon, menu and global hotkeys ----------

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	ptX     int32
	ptY     int32
	private uint32
}

type wndClassEx struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type notifyIconData struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         [16]byte
	hBalloonIcon     uintptr
}

const (
	wmApp        = 0x8000
	wmTray       = wmApp + 1
	wmHotkey     = 0x0312
	wmCommand    = 0x0111
	wmLButtonUp  = 0x0202
	wmRButtonUp  = 0x0205
	nimAdd       = 0
	nimModify    = 1
	nimDelete    = 2
	nifMessage   = 1
	nifIcon      = 2
	nifTip       = 4
	mfString     = 0
	mfSeparator  = 0x800
	mfChecked    = 0x8
	mfGrayed     = 0x1
	mfPopup      = 0x10
	cmdOpen      = 1
	cmdBypass    = 2
	cmdAuto      = 3
	cmdQuit      = 9
	cmdPresetMin = 100
)

var tray struct {
	mu          sync.Mutex
	nid         notifyIconData
	hwnd        uintptr
	app         *App
	taskbarMsg  uint32
	menuPresets []string
}

func setTip(text string) {
	tray.mu.Lock()
	defer tray.mu.Unlock()
	if tray.hwnd == 0 {
		return
	}
	for i := range tray.nid.szTip {
		tray.nid.szTip[i] = 0
	}
	t, _ := syscall.UTF16FromString(text)
	if len(t) > 127 {
		t = append(t[:126], 0)
	}
	copy(tray.nid.szTip[:], t)
	tray.nid.uFlags = nifTip
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&tray.nid)))
}

func updateTip(a *App) {
	_, active, enabled, _ := a.trayInfo()
	if active == "" {
		active = "Custom"
	}
	if !enabled {
		setTip("Tonebench: bypassed")
		return
	}
	setTip("Tonebench: " + active)
}

func addTrayIcon() {
	tray.mu.Lock()
	defer tray.mu.Unlock()
	tray.nid.uFlags = nifMessage | nifIcon | nifTip
	procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&tray.nid)))
}

func showTrayMenu(hwnd uintptr) {
	a := tray.app
	names, active, enabled, auto := a.trayInfo()
	menu, _, _ := procCreatePopupMenu.Call()
	sub, _, _ := procCreatePopupMenu.Call()
	add := func(m uintptr, flags uintptr, id int, text string) {
		procAppendMenuW.Call(m, flags, uintptr(id), uintptr(unsafe.Pointer(u16(text))))
	}
	add(menu, mfString, cmdOpen, "Open Tonebench")
	add(menu, mfSeparator, 0, "")
	tray.menuPresets = names
	for i, n := range names {
		f := uintptr(mfString)
		if n == active {
			f |= mfChecked
		}
		add(sub, f, cmdPresetMin+i, n)
	}
	label := "Preset: " + active
	if active == "" {
		label = "Preset: Custom"
	}
	procAppendMenuW.Call(menu, mfPopup, sub, uintptr(unsafe.Pointer(u16(label))))
	f := uintptr(mfString)
	if enabled {
		f |= mfChecked
	}
	add(menu, f, cmdBypass, "Sound processing on\tCtrl+Alt+0")
	f = mfString
	if auto {
		f |= mfChecked
	}
	add(menu, f, cmdAuto, "Switch presets by app")
	add(menu, mfSeparator, 0, "")
	add(menu, mfString, cmdQuit, "Quit Tonebench")

	var pt struct{ x, y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(menu, 0x100|0x2|0x20 /*RETURNCMD|RIGHTBUTTON|BOTTOMALIGN*/, uintptr(pt.x), uintptr(pt.y), 0, hwnd, 0)
	procPostMessageW.Call(hwnd, 0, 0, 0)
	procDestroyMenu.Call(menu) // also destroys the submenu
	handleCommand(int(cmd))
}

func handleCommand(cmd int) {
	a := tray.app
	switch {
	case cmd == cmdOpen:
		go showUI()
	case cmd == cmdBypass:
		a.toggleBypass()
	case cmd == cmdAuto:
		_, _, _, auto := a.trayInfo()
		a.setAutoSwitch(!auto)
	case cmd == cmdQuit:
		tray.mu.Lock()
		procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&tray.nid)))
		tray.mu.Unlock()
		procPostQuitMessage.Call(0)
	case cmd >= cmdPresetMin && cmd-cmdPresetMin < len(tray.menuPresets):
		a.applyPreset(tray.menuPresets[cmd-cmdPresetMin])
	}
}

func handleHotkey(n int) {
	a := tray.app
	if n == 0 {
		a.toggleBypass()
	} else {
		a.mu.Lock()
		name := ""
		if n-1 < len(a.state.Hotkeys) {
			name = a.state.Hotkeys[n-1]
		}
		a.mu.Unlock()
		if name == "" {
			return
		}
		a.applyPreset(name)
	}
	procMessageBeep.Call(0xFFFFFFFF) // tiny click so you know it switched
}

var wndProc = syscall.NewCallback(func(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch uint32(msg) {
	case wmTray:
		switch uint32(lParam & 0xFFFF) {
		case wmLButtonUp:
			go showUI()
		case wmRButtonUp:
			showTrayMenu(hwnd)
		}
		return 0
	case wmHotkey:
		go handleHotkey(int(wParam) - 100)
		return 0
	case wmQuitRequest:
		handleCommand(cmdQuit)
		return 0
	}
	if tray.taskbarMsg != 0 && uint32(msg) == tray.taskbarMsg {
		addTrayIcon() // Explorer restarted: put the icon back
		go updateTip(tray.app)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return r
})

// runTray owns a hidden window for the tray icon and hotkeys. Returns on Quit.
func runTray(a *App) {
	runtime.LockOSThread()
	tray.app = a
	hInst, _, _ := procGetModuleHandleW.Call(0)
	cls := u16("TonebenchTray")
	wc := wndClassEx{lpfnWndProc: wndProc, hInstance: hInst, lpszClassName: cls}
	wc.cbSize = uint32(unsafe.Sizeof(wc))
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	hwnd, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(u16("Tonebench tray"))),
		0, 0, 0, 0, 0, 0, 0, hInst, 0)
	if hwnd == 0 {
		log.Println("tray window failed:", err)
		select {} // keep serving without a tray
	}
	tm, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(u16("TaskbarCreated"))))
	tray.taskbarMsg = uint32(tm)

	cx, _, _ := procGetSystemMetrics.Call(49) // SM_CXSMICON
	cy, _, _ := procGetSystemMetrics.Call(50)
	icon, _, _ := procLoadImageW.Call(hInst, 1, 1 /*IMAGE_ICON*/, cx, cy, 0)

	tray.mu.Lock()
	tray.hwnd = hwnd
	tray.nid.cbSize = uint32(unsafe.Sizeof(tray.nid))
	tray.nid.hWnd = hwnd
	tray.nid.uID = 1
	tray.nid.uCallbackMessage = wmTray
	tray.nid.hIcon = icon
	copy(tray.nid.szTip[:], syscall.StringToUTF16("Tonebench"))
	tray.mu.Unlock()
	// Explorer may not be ready yet right after login: retry for a while.
	go func() {
		for i := 0; i < 30; i++ {
			tray.mu.Lock()
			tray.nid.uFlags = nifMessage | nifIcon | nifTip
			r, _, _ := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&tray.nid)))
			tray.mu.Unlock()
			if r != 0 {
				updateTip(a)
				return
			}
			time.Sleep(2 * time.Second)
		}
		log.Println("couldn't add tray icon")
	}()
	a.onChange = func() { updateTip(a) }

	const modAlt, modCtrl, modNoRepeat = 0x1, 0x2, 0x4000
	for i := 0; i <= 9; i++ {
		if r, _, err := procRegisterHotKey.Call(hwnd, uintptr(100+i), modAlt|modCtrl|modNoRepeat, uintptr('0'+i)); r == 0 {
			log.Printf("hotkey Ctrl+Alt+%d unavailable: %v", i, err)
		}
	}

	var m winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// ---------- install / update ----------

func installDir() string { return filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", appName) }

// claimInstance is true for the first Tonebench in this Windows session. The
// handle is kept open on purpose; Windows releases it when the process ends.
func claimInstance() bool {
	h, _, err := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(u16(`Local\Tonebench`))))
	if h != 0 && err == syscall.ERROR_ALREADY_EXISTS {
		procCloseHandle.Call(h)
		return false
	}
	return true
}

// stopRunning closes this user's running Tonebench (any version) so its exe can
// be replaced or removed.
func stopRunning(dataDir string) {
	if !callRunning(dataDir, "/api/ping") {
		return
	}
	callRunning(dataDir, "/api/quit")
	if !waitStopped(dataDir, 6*time.Second) {
		// Versions before 1.3 can't be asked to quit.
		_ = hidden(exec.Command("taskkill", "/F", "/IM", "Tonebench.exe", "/FI", fmt.Sprintf("PID ne %d", os.Getpid()),
			"/FI", "USERNAME eq "+os.Getenv("USERNAME"))).Run()
		waitStopped(dataDir, 4*time.Second)
	}
	time.Sleep(500 * time.Millisecond)
}

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	tmp := dst + ".new"
	if err := os.WriteFile(tmp, b, 0755); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func createShortcut(target string) {
	ps := `$l = Join-Path $env:APPDATA 'Microsoft\Windows\Start Menu\Programs\Tonebench.lnk'; ` +
		`$s = (New-Object -ComObject WScript.Shell).CreateShortcut($l); $s.TargetPath = $env:TB_EXE; ` +
		`$s.WorkingDirectory = Split-Path $env:TB_EXE; $s.Description = 'Tonebench'; $s.Save()`
	cmd := hidden(exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", ps))
	cmd.Env = append(os.Environ(), "TB_EXE="+target)
	if out, err := cmd.CombinedOutput(); err != nil {
		log.Println("shortcut:", err, string(out))
	}
}

// selfInstall: when started from anywhere other than the install folder, close any
// running copy, install this exe, and start the installed one. Returns true if it
// handed off (caller should exit).
func selfInstall(dataDir string, background bool) bool {
	if os.Getenv("LOCALAPPDATA") == "" {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	target := filepath.Join(installDir(), "Tonebench.exe")
	if strings.EqualFold(filepath.Clean(exe), filepath.Clean(target)) {
		return false
	}
	stopRunning(dataDir)
	if err := os.MkdirAll(installDir(), 0755); err != nil {
		log.Println("install dir:", err)
		return false
	}
	for i := 0; i < 20; i++ {
		if err = copyFile(exe, target); err == nil {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if err != nil {
		log.Println("install failed, running in place:", err)
		return false
	}
	createShortcut(target)
	args := []string{}
	if background {
		args = append(args, "--background")
	}
	if err := exec.Command(target, args...).Start(); err != nil {
		log.Println("launch installed copy:", err)
		return false
	}
	return true
}

const uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\Tonebench`

// refreshInstallInfo keeps the entries that point at this exe up to date: start
// with Windows (only if it is on) and the listing in Windows Settings > Apps.
func refreshInstallInfo() {
	if v := regString(hkeyCurrentUser, runKey, appName); v != "" && !strings.EqualFold(v, autostartCommand()) {
		_ = setAutostart(true)
	}
	exe := installedExe()
	if notInstalled() {
		return
	}
	for name, v := range map[string]any{
		"DisplayName": appName, "DisplayVersion": appVersion, "DisplayIcon": exe, "InstallLocation": installDir(),
		"UninstallString": `"` + exe + `" --uninstall`, "QuietUninstallString": `"` + exe + `" --uninstall --yes`,
		"NoModify": uint32(1), "NoRepair": uint32(1), "EstimatedSize": uint32(7200),
	} {
		if err := regSet(uninstallKey, name, v); err != nil {
			log.Println("uninstall entry:", err)
		}
	}
}

// uninstall puts Equalizer APO back, then removes everything Tonebench added.
func uninstall(dataDir string, yes bool) {
	var st State
	if b, err := os.ReadFile(filepath.Join(dataDir, "state.json")); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	engine := ""
	what := "Equalizer APO stays installed and goes back to the settings it had before."
	if st.OwnEngine {
		engine, what = "engine", "This also removes Equalizer APO, which Tonebench installed. Your sound goes back to how it was and pauses for a moment."
	}
	if !yes && !askYesNo("Uninstall Tonebench?\n\n"+what) {
		return
	}
	keepPresets := yes || askYesNo("Keep your presets and settings, in case you install Tonebench again?")
	stopRunning(dataDir)
	left := ""
	if info := detectAPO(); info.Found {
		if _, linked, _ := readUserConfig(info.ConfigDir); linked {
			if err := unlink(info.ConfigDir); err != nil {
				left += "\n\nEqualizer APO's config couldn't be changed back: " + err.Error()
			}
		}
		_ = os.Remove(filepath.Join(info.ConfigDir, includeFile))
		if _, err := os.Stat(pluginDir(info)); err == nil || st.OwnEngine {
			time.Sleep(time.Second) // let the audio service let go of the compressor
			if err := runElevated("--remove-setup", engine); err != nil {
				keepPresets = true // and with them the note that Equalizer APO is ours
				if st.OwnEngine {
					left += "\n\nEqualizer APO is still installed. You can remove it in Windows Settings > Apps."
				} else {
					left += "\n\nThe compressor is still in " + pluginDir(info) + ", because removing it needs an admin."
				}
			} else if st.OwnEngine { // if it comes back, someone else installed it
				st.OwnEngine = false
				_ = saveJSON(filepath.Join(dataDir, "state.json"), st)
			}
		}
	}
	_ = setAutostart(false)
	_ = setMixStart(false)
	_ = os.Remove(filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs\Tonebench.lnk`))
	procRegDeleteTreeW.Call(hkeyCurrentUser, uintptr(unsafe.Pointer(u16(uninstallKey))))
	if keepPresets {
		for _, n := range []string{"webview", "session", "tonebench.log", "tonebench.old.log"} {
			_ = os.RemoveAll(filepath.Join(dataDir, n))
		}
	} else {
		_ = os.RemoveAll(dataDir)
	}
	// A program can't delete itself while it runs, so a hidden command does it after.
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"))
	cmd.Dir = os.TempDir()
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow,
		CmdLine: `cmd.exe /c ping -n 4 127.0.0.1 >nul & rmdir /s /q "` + installDir() + `"`}
	if !yes {
		showInfo("Tonebench was uninstalled." + left)
	}
	if err := cmd.Start(); err != nil && !yes {
		showInfo("You can delete this folder now:\n" + installDir())
	}
}

const wmQuitRequest = wmApp + 2

func requestQuit() {
	tray.mu.Lock()
	h := tray.hwnd
	tray.mu.Unlock()
	if h != 0 {
		procPostMessageW.Call(h, wmQuitRequest, 0, 0)
	} else {
		os.Exit(0)
	}
}

func updateDir() string { return filepath.Join(installDir(), "update") }

// runUpdate starts the new version from a folder of its own. From there it does what
// it does when started from a download: close this one, take its place and start.
func runUpdate(exe []byte) error {
	if err := os.MkdirAll(updateDir(), 0755); err != nil {
		return err
	}
	path := filepath.Join(updateDir(), "Tonebench.exe")
	if err := os.WriteFile(path, exe, 0755); err != nil {
		return err
	}
	return exec.Command(path).Start()
}

func cleanUpdate() {
	time.Sleep(10 * time.Second)
	_ = os.RemoveAll(updateDir())
}
