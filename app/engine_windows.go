//go:build windows

package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	ole32                    = syscall.NewLazyDLL("ole32.dll")
	procCoInitializeEx       = ole32.NewProc("CoInitializeEx")
	procCoUninitialize       = ole32.NewProc("CoUninitialize")
	procCoCreateInstance     = ole32.NewProc("CoCreateInstance")
	procCoTaskMemFree        = ole32.NewProc("CoTaskMemFree")
	procRegCreateKeyExW      = advapi32.NewProc("RegCreateKeyExW")
	procRegSetValueExW       = advapi32.NewProc("RegSetValueExW")
	procRegDeleteValueW      = advapi32.NewProc("RegDeleteValueW")
	procRegEnumValueW        = advapi32.NewProc("RegEnumValueW")
	procLookupPrivilegeValue = advapi32.NewProc("LookupPrivilegeValueW")
	procAdjustPrivileges     = advapi32.NewProc("AdjustTokenPrivileges")
)

const (
	renderKey    = `SOFTWARE\Microsoft\Windows\CurrentVersion\MMDevices\Audio\Render\`
	childAPOsKey = `SOFTWARE\EqualizerAPO\Child APOs`
)

var guidRe = regexp.MustCompile(`^\{[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}\}$`)

func unsupportedPC() bool {
	return strings.EqualFold(regString(hkeyLocalMachine, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`, "PROCESSOR_ARCHITECTURE"), "ARM64")
}

// ---------- which device is playing ----------

type comObject struct{ vtbl *[16]uintptr }

func (o *comObject) call(method int, args ...uintptr) int32 {
	r, _, _ := syscall.SyscallN(o.vtbl[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return int32(r)
}

func defaultDeviceID() string {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, _ := procCoInitializeEx.Call(0, 0); int32(r) >= 0 {
		defer procCoUninitialize.Call()
	}
	clsid := syscall.GUID{Data1: 0xBCDE0395, Data2: 0xE52F, Data3: 0x467C, Data4: [8]byte{0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E}}
	iid := syscall.GUID{Data1: 0xA95664D2, Data2: 0x9614, Data3: 0x4F35, Data4: [8]byte{0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6}}
	var enum, dev *comObject
	if r, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsid)), 0, 23, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&enum))); int32(r) < 0 || enum == nil {
		return ""
	}
	defer enum.call(2) // Release
	// GetDefaultAudioEndpoint: playback, for games and system sounds
	if enum.call(4, 0, 0, uintptr(unsafe.Pointer(&dev))) < 0 || dev == nil {
		return ""
	}
	defer dev.call(2)
	var p *uint16
	if dev.call(5, uintptr(unsafe.Pointer(&p))) < 0 || p == nil { // GetId: "{0.0.0.00000000}.{guid}"
		return ""
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	n := 0
	for n < 200 && *(*uint16)(unsafe.Add(unsafe.Pointer(p), n*2)) != 0 {
		n++
	}
	id := syscall.UTF16ToString(unsafe.Slice(p, n))
	if i := strings.LastIndex(id, "{"); i >= 0 && guidRe.MatchString(id[i:]) {
		return id[i:]
	}
	return ""
}

func currentDevice() Device {
	id := defaultDeviceID()
	if id == "" {
		return Device{}
	}
	props := renderKey + id + `\Properties`
	kind := regString(hkeyLocalMachine, props, "{a45c254e-df1c-4efd-8020-67d146a850e0},2")
	name := regString(hkeyLocalMachine, props, "{b3f8fa53-0004-438e-9003-51a46e139bfc},6")
	if kind != "" && name != "" {
		name = kind + " (" + name + ")"
	} else {
		name += kind
	}
	fx, _ := readFx(id)
	return Device{ID: id, Name: name, Attached: isAttached(fx)}
}

func deviceAttached(id string) bool {
	fx, _ := readFx(id)
	return isAttached(fx)
}

// readFx returns a device's effect settings by name. Values that aren't text are
// listed with an empty string.
func readFx(id string) (map[string]string, bool) {
	fx := map[string]string{}
	var h syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, u16(renderKey+id+`\FxProperties`), 0, syscall.KEY_READ, &h) != nil {
		return fx, false
	}
	defer syscall.RegCloseKey(h)
	for i := 0; ; i++ {
		name := make([]uint16, 512)
		n := uint32(len(name))
		if r, _, _ := procRegEnumValueW.Call(uintptr(h), uintptr(i), uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&n)), 0, 0, 0, 0); r != 0 {
			return fx, true
		}
		k := strings.ToLower(syscall.UTF16ToString(name[:n]))
		fx[k] = regString(hkeyLocalMachine, renderKey+id+`\FxProperties`, k)
	}
}

// ---------- the admin part ----------

// enablePrivileges lets an admin process write to registry keys that belong to
// Windows itself, without changing who owns them.
func enablePrivileges(names ...string) error {
	const adjust, query = 0x20, 0x8
	p, _ := syscall.GetCurrentProcess()
	var t syscall.Token
	if err := syscall.OpenProcessToken(p, adjust|query, &t); err != nil {
		return err
	}
	defer t.Close()
	for _, n := range names {
		tp := struct {
			count  uint32
			lo, hi uint32
			attr   uint32
		}{count: 1, attr: 2}
		if r, _, err := procLookupPrivilegeValue.Call(0, uintptr(unsafe.Pointer(u16(n))), uintptr(unsafe.Pointer(&tp.lo))); r == 0 {
			return err
		}
		if r, _, err := procAdjustPrivileges.Call(uintptr(t), 0, uintptr(unsafe.Pointer(&tp)), 0, 0, 0); r == 0 || err != syscall.Errno(0) {
			return fmt.Errorf("%s: %v", n, err)
		}
	}
	return nil
}

func openMachineKey(path string) (syscall.Handle, error) {
	var h syscall.Handle
	r, _, _ := procRegCreateKeyExW.Call(uintptr(syscall.HKEY_LOCAL_MACHINE), uintptr(unsafe.Pointer(u16(path))), 0, 0,
		4 /*REG_OPTION_BACKUP_RESTORE*/, syscall.KEY_ALL_ACCESS, 0, uintptr(unsafe.Pointer(&h)), 0)
	if r != 0 {
		return 0, fmt.Errorf("%s: %w", path, syscall.Errno(r))
	}
	return h, nil
}

func setValue(h syscall.Handle, name, v string, multi bool) error {
	d, err := syscall.UTF16FromString(v)
	if err != nil {
		return err
	}
	typ := uintptr(1)
	if multi {
		typ, d = 7, append(d, 0)
	}
	if r, _, _ := procRegSetValueExW.Call(uintptr(h), uintptr(unsafe.Pointer(u16(name))), 0, typ, uintptr(unsafe.Pointer(&d[0])), uintptr(len(d)*2)); r != 0 {
		return fmt.Errorf("%s: %w", name, syscall.Errno(r))
	}
	return nil
}

func attachDevice(id, installDir string) error {
	if !guidRe.MatchString(id) {
		return errors.New("not a device id")
	}
	fx, exists := readFx(id)
	if isAttached(fx) {
		return nil
	}
	if err := enablePrivileges("SeBackupPrivilege", "SeRestorePrivilege"); err != nil {
		return err
	}
	combined := regString(hkeyLocalMachine, renderKey+id+`\Properties`, "{b3f8fa53-0004-438e-9003-51a46e139bfc},41") != ""
	plan := planAttach(fx, exists, combined)
	if exists { // Equalizer APO's uninstaller cleans up .reg files here
		_ = hidden(exec.Command(system32("reg.exe"), "export", `HKLM\`+renderKey+id+`\FxProperties`, filepath.Join(installDir, "backup_"+strings.Trim(id, "{}")+".reg"), "/y")).Run()
	}

	child, err := openMachineKey(childAPOsKey + `\` + id)
	if err != nil {
		return err
	}
	defer syscall.RegCloseKey(child)
	for k, v := range plan.Child {
		if err := setValue(child, k, v, false); err != nil {
			return err
		}
	}
	dev, err := openMachineKey(renderKey + id + `\FxProperties`)
	if err != nil {
		return err
	}
	defer syscall.RegCloseKey(dev)
	for _, k := range plan.Modes {
		if _, ok := fx[k]; !ok {
			if err := setValue(dev, k, defaultMode, true); err != nil {
				return err
			}
		}
	}
	for k, v := range plan.Set {
		if err := setValue(dev, k, v, false); err != nil {
			return err
		}
	}
	for _, k := range plan.Delete {
		procRegDeleteValueW.Call(uintptr(dev), uintptr(unsafe.Pointer(u16(k))))
	}
	if now, _ := readFx(id); !isAttached(now) {
		return errors.New("the change didn't stick")
	}
	return nil
}

func system32(name string) string { return filepath.Join(os.Getenv("SystemRoot"), "System32", name) }

// restartAudio makes Windows load the changes. Sound stops for a moment.
func restartAudio() error {
	return hidden(exec.Command(system32(`WindowsPowerShell\v1.0\powershell.exe`), "-NoProfile", "-NonInteractive", "-Command",
		"Restart-Service -Name AudioSrv -Force -ErrorAction Stop")).Run()
}

// installEngine downloads and silently installs Equalizer APO. Its installer ends
// by opening its Device Selector and waiting; that is closed, because Tonebench
// attaches the device itself.
func installEngine() error {
	if unsupportedPC() {
		return errUnsupported
	}
	// Only admins can write here, so nothing can swap the file after the check.
	dir, err := os.MkdirTemp(os.Getenv("ProgramFiles"), "TonebenchSetup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	exe := filepath.Join(dir, "EqualizerAPO.exe")
	if err := downloadEngine(exe); err != nil {
		return err
	}
	cmd := exec.Command(exe, "/S")
	if err := cmd.Start(); err != nil {
		return errEngine
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	limit := time.After(4 * time.Minute)
	for {
		select {
		case <-done: // its exit code only says whether the Device Selector asked for a restart
			info := detectAPO()
			if _, err := os.Stat(filepath.Join(info.InstallDir, "EqualizerAPO.dll")); !info.Found || err != nil {
				return errEngine
			}
			return nil
		case <-limit:
			_ = cmd.Process.Kill()
			return errEngine
		case <-time.After(400 * time.Millisecond):
			_ = hidden(exec.Command(system32("taskkill.exe"), "/F", "/IM", "DeviceSelector.exe")).Run()
		}
	}
}

// removeEngine runs Equalizer APO's own uninstaller, for people who only have it
// because Tonebench installed it.
func removeEngine() error {
	info := detectAPO()
	un := filepath.Join(info.InstallDir, "Uninstall.exe")
	if _, err := os.Stat(un); !info.Found || err != nil {
		return nil
	}
	cmd := exec.Command(un)
	// _?= makes it run in place, so waiting for it works. It must come last, unquoted.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `"` + un + `" /S _?=` + info.InstallDir}
	if err := cmd.Run(); err != nil {
		return err
	}
	_ = restartAudio()
	if strings.EqualFold(filepath.Base(info.InstallDir), "EqualizerAPO") {
		_ = filepath.WalkDir(info.InstallDir, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				removeOrDefer(p)
			}
			return nil
		})
		if err := os.RemoveAll(info.InstallDir); err != nil {
			log.Println("left for the next restart:", err)
			removeOrDefer(info.InstallDir)
		}
	}
	return nil
}
