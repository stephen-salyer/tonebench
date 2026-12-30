//go:build windows

package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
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

	procInitSecurityDescriptor    = advapi32.NewProc("InitializeSecurityDescriptor")
	procSetSecurityDescriptorDacl = advapi32.NewProc("SetSecurityDescriptorDacl")
	procCreateNamedPipeW          = kernel32.NewProc("CreateNamedPipeW")
	procConnectNamedPipe          = kernel32.NewProc("ConnectNamedPipe")
	procGetTickCount64            = kernel32.NewProc("GetTickCount64")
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

func newEnumerator() *comObject {
	clsid := syscall.GUID{Data1: 0xBCDE0395, Data2: 0xE52F, Data3: 0x467C, Data4: [8]byte{0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E}}
	iid := syscall.GUID{Data1: 0xA95664D2, Data2: 0x9614, Data3: 0x4F35, Data4: [8]byte{0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6}}
	var enum *comObject
	if r, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsid)), 0, 23, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&enum))); int32(r) < 0 || enum == nil {
		return nil
	}
	return enum
}

func defaultDeviceID() string {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, _ := procCoInitializeEx.Call(0, 0); int32(r) >= 0 {
		defer procCoUninitialize.Call()
	}
	enum := newEnumerator()
	if enum == nil {
		return ""
	}
	var dev *comObject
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

// playbackDevices lists the devices that are plugged in and turned on.
func playbackDevices() (out []Device) {
	now := defaultDeviceID()
	for _, id := range subKeys(strings.TrimSuffix(renderKey, `\`)) {
		if !guidRe.MatchString(id) || (regDword(hkeyLocalMachine, renderKey+id, "DeviceState") != 1 && !strings.EqualFold(id, now)) {
			continue
		}
		props := renderKey + id + `\Properties`
		kind := regString(hkeyLocalMachine, props, "{a45c254e-df1c-4efd-8020-67d146a850e0},2")
		name := regString(hkeyLocalMachine, props, "{b3f8fa53-0004-438e-9003-51a46e139bfc},6")
		bus := regString(hkeyLocalMachine, props, "{a45c254e-df1c-4efd-8020-67d146a850e0},24")
		if kind != "" && name != "" {
			name = kind + " (" + name + ")"
		} else {
			name += kind
		}
		fx, _ := readFx(id)
		out = append(out, Device{ID: id, Name: name, Attached: isAttached(fx), Raw: strings.EqualFold(fx[fxMFX], apoPostMix), Current: strings.EqualFold(id, now), Virtual: looksVirtual(bus, name)})
	}
	return out
}

func regDword(root uintptr, key, value string) uint32 {
	var v, size uint32 = 0, 4
	procRegGetValueW.Call(root, uintptr(unsafe.Pointer(u16(key))), uintptr(unsafe.Pointer(u16(value))), 0x10, /*RRF_RT_REG_DWORD*/
		0, uintptr(unsafe.Pointer(&v)), uintptr(unsafe.Pointer(&size)))
	return v
}

// bootTime is when Windows last really started, in seconds. Shutting down with Fast
// Startup doesn't count, and doesn't reload the sound system either.
func bootTime() int64 {
	ms, _, _ := procGetTickCount64.Call()
	return time.Now().Unix() - int64(ms/1000)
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

// attachDevice turns Equalizer APO on for a device, then checks that Windows runs
// it there. If not, it tries the next pair of effect stages. It also works for a
// device that already has it, to repair one where it doesn't run.
func attachDevice(id, installDir string) error {
	if !guidRe.MatchString(id) {
		return errDevice
	}
	fx, exists := readFx(id)
	if err := enablePrivileges("SeBackupPrivilege", "SeRestorePrivilege"); err != nil {
		return err
	}
	if isAttached(fx) {
		record := map[string]string{}
		for _, k := range fxSlots {
			record[k] = regString(hkeyLocalMachine, childAPOsKey+`\`+id, k)
		}
		fx, exists = originalFx(fx, record)
	} else if exists { // Equalizer APO's uninstaller cleans up .reg files here
		_ = hidden(exec.Command(system32("reg.exe"), "export", `HKLM\`+renderKey+id+`\FxProperties`, filepath.Join(installDir, "backup_"+strings.Trim(id, "{}")+".reg"), "/y")).Run()
	}
	combined := regString(hkeyLocalMachine, renderKey+id+`\Properties`, "{b3f8fa53-0004-438e-9003-51a46e139bfc},41") != ""
	modes := modesToTry(fx, exists, combined)
	heard := listenForEngine()
	defer deleteMachineValue(`SOFTWARE\EqualizerAPO`, testPipeValue)
	for _, mode := range modes {
		if err := applyPlan(id, fx, planAttach(fx, exists, mode)); err != nil {
			log.Println("attach:", err)
			return errDevice
		}
		if err := restartAudio(); err != nil {
			log.Println("audio service:", err)
			return needsRestart
		}
		ran, opened := engineRuns(id, heard)
		log.Printf("device %s, stages %d: opened %v, running %v", id, mode, opened, ran)
		if ran {
			return nil
		}
		if !opened { // in use by a program that doesn't share it, or not back yet
			return unconfirmed
		}
	}
	// It may still start with the next restart of Windows. Keep the likeliest one.
	if applyPlan(id, fx, planAttach(fx, exists, modes[0])) != nil {
		return errDevice
	}
	_ = restartAudio()
	return unconfirmed
}

// applyPlan writes a plan. original is what the device had before the first one, so
// that trying a second plan also undoes the first.
func applyPlan(id string, original map[string]string, plan attachPlan) error {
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
		if _, ok := original[k]; !ok {
			if err := setValue(dev, k, defaultMode, true); err != nil {
				return err
			}
		}
	}
	for _, k := range fxSlots {
		v := plan.Set[k]
		if v == "" && !slices.Contains(plan.Delete, k) {
			v = original[k]
		}
		if v == "" {
			deleteValue(dev, k)
		} else if err := setValue(dev, k, v, false); err != nil {
			return err
		}
	}
	if t := plan.Set[fxTitle]; t != "" {
		_ = setValue(dev, fxTitle, t, false)
	}
	deleteValue(dev, fxDisabled)
	return nil
}

func deleteValue(h syscall.Handle, name string) {
	procRegDeleteValueW.Call(uintptr(h), uintptr(unsafe.Pointer(u16(name))))
}

func deleteMachineValue(key, name string) {
	if h, err := openMachineKey(key); err == nil {
		deleteValue(h, name)
		syscall.RegCloseKey(h)
	}
}

// detachAll puts every playback device back to how it was before Equalizer APO,
// from that program's own records.
func detachAll() {
	if enablePrivileges("SeBackupPrivilege", "SeRestorePrivilege") != nil {
		return
	}
	for _, id := range subKeys(childAPOsKey) {
		if err := detachOne(id); err != nil {
			log.Println("detach:", err)
		}
	}
}

// detachDevice does the same for one device.
func detachDevice(id string) error {
	if err := enablePrivileges("SeBackupPrivilege", "SeRestorePrivilege"); err != nil {
		return err
	}
	if err := detachOne(id); err != nil {
		log.Println("detach:", err)
		return errDevice
	}
	if restartAudio() != nil {
		return needsRestart
	}
	return nil
}

func detachOne(id string) error {
	fx, exists := readFx(id)
	if !guidRe.MatchString(id) || !exists || !isAttached(fx) {
		return nil
	}
	dev, err := openMachineKey(renderKey + id + `\FxProperties`)
	if err != nil {
		return err
	}
	defer syscall.RegCloseKey(dev)
	for _, k := range fxSlots {
		switch was := regString(hkeyLocalMachine, childAPOsKey+`\`+id, k); was {
		case "": // no record: only take out what is Equalizer APO's
			if strings.EqualFold(fx[k], apoPreMix) || strings.EqualFold(fx[k], apoPostMix) {
				deleteValue(dev, k)
			}
		case "!KEY":
			deleteValue(dev, fxTitle)
			fallthrough
		case "!VALUE":
			deleteValue(dev, k)
		default:
			if err := setValue(dev, k, was, false); err != nil {
				return err
			}
		}
	}
	procRegDeleteTreeW.Call(hkeyLocalMachine, uintptr(unsafe.Pointer(u16(childAPOsKey+`\`+id))))
	return nil
}

func subKeys(path string) (out []string) {
	var h syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, u16(path), 0, syscall.KEY_READ, &h) != nil {
		return nil
	}
	defer syscall.RegCloseKey(h)
	for i := uint32(0); ; i++ {
		name := make([]uint16, 256)
		n := uint32(len(name))
		if syscall.RegEnumKeyEx(h, i, &name[0], &n, nil, nil, nil, nil) != nil {
			return out
		}
		out = append(out, syscall.UTF16ToString(name[:n]))
	}
}

// ---------- is it really running? ----------

// Equalizer APO can report on a named pipe when Windows starts it on a device. Its
// Device Selector uses the same thing to test an installation.
const (
	testPipeValue = "DeviceTestPipeName"
	testPipeName  = "TonebenchDeviceTest"
)

func listenForEngine() <-chan string {
	heard := make(chan string, 64)
	// The audio service runs as another user, so the pipe has to let anyone write.
	// All it accepts is "this stage started on that device".
	var sd [64]byte
	procInitSecurityDescriptor.Call(uintptr(unsafe.Pointer(&sd[0])), 1)
	procSetSecurityDescriptorDacl.Call(uintptr(unsafe.Pointer(&sd[0])), 1, 0, 0)
	go func() {
		sa := &syscall.SecurityAttributes{SecurityDescriptor: uintptr(unsafe.Pointer(&sd[0]))}
		sa.Length = uint32(unsafe.Sizeof(*sa))
		for {
			h, _, _ := procCreateNamedPipeW.Call(uintptr(unsafe.Pointer(u16(`\\.\pipe\`+testPipeName))), 1, /*inbound*/
				4|2|8 /*messages, local only*/, 255, 0, 1024, 0, uintptr(unsafe.Pointer(sa)))
			if syscall.Handle(h) == syscall.InvalidHandle {
				return
			}
			procConnectNamedPipe.Call(h, 0)
			buf := make([]byte, 1024)
			var n uint32
			if syscall.ReadFile(syscall.Handle(h), buf, &n, nil) == nil && n > 0 {
				select {
				case heard <- string(buf[:n]):
				default:
				}
			}
			syscall.CloseHandle(syscall.Handle(h))
		}
	}()
	if k, err := openMachineKey(`SOFTWARE\EqualizerAPO`); err == nil {
		_ = setValue(k, testPipeValue, testPipeName, false)
		syscall.RegCloseKey(k)
	}
	return heard
}

// engineRuns opens the device without playing anything, which makes Windows start
// its effects, and waits for the stage that does the equalizing to report in.
func engineRuns(id string, heard <-chan string) (ran, opened bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, _ := procCoInitializeEx.Call(0, 0); int32(r) >= 0 {
		defer procCoUninitialize.Call()
	}
	for len(heard) > 0 {
		<-heard
	}
	var closeStream func()
	for i := 0; i < 40 && closeStream == nil; i++ { // Bluetooth takes a while to come back
		if closeStream = openStream(id); closeStream == nil {
			time.Sleep(250 * time.Millisecond)
		}
	}
	if closeStream == nil {
		return false, false
	}
	defer closeStream()
	limit := time.After(4 * time.Second)
	for {
		select {
		case m := <-heard:
			var msg struct{ DeviceGUID, Stage, Phase string }
			if json.Unmarshal([]byte(m), &msg) == nil && msg.Stage == "PostMix" && msg.Phase == "Initialize" && strings.EqualFold(msg.DeviceGUID, id) {
				return true, true
			}
		case <-limit:
			return false, true
		}
	}
}

func openStream(id string) func() {
	enum := newEnumerator()
	if enum == nil {
		return nil
	}
	defer enum.call(2)
	var dev, client *comObject
	if enum.call(5, uintptr(unsafe.Pointer(u16("{0.0.0.00000000}."+id))), uintptr(unsafe.Pointer(&dev))) < 0 || dev == nil { // GetDevice
		return nil
	}
	defer dev.call(2)
	iid := syscall.GUID{Data1: 0x1CB9AD4C, Data2: 0xDBFA, Data3: 0x4C32, Data4: [8]byte{0xB1, 0x78, 0xC2, 0xF5, 0x68, 0xA7, 0x03, 0xB2}} // IAudioClient
	if dev.call(3, uintptr(unsafe.Pointer(&iid)), 23, 0, uintptr(unsafe.Pointer(&client))) < 0 || client == nil {                        // Activate
		return nil
	}
	var format *byte
	if client.call(8, uintptr(unsafe.Pointer(&format))) < 0 || format == nil { // GetMixFormat
		client.call(2)
		return nil
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(format)))
	if client.call(3, 0 /*shared*/, 0, 1000000 /*100 ms*/, 0, uintptr(unsafe.Pointer(format)), 0) < 0 { // Initialize
		client.call(2)
		return nil
	}
	return func() { client.call(2) }
}

func system32(name string) string { return filepath.Join(os.Getenv("SystemRoot"), "System32", name) }

// restartAudio makes Windows load the changes. Sound stops for a moment.
//
// Other programs can have services that depend on the audio service. If one of
// those doesn't come back, Windows reports an error although sound itself is fine,
// so what counts is whether the audio service has a new process.
const restartScript = `
function Id { (Get-CimInstance Win32_Service -Filter "Name='AudioSrv'").ProcessId }
$old = Id
$others = @(Get-Service AudioSrv -DependentServices | Where-Object Status -eq Running)
try { Restart-Service AudioSrv -Force -ErrorAction Stop; exit 0 } catch { "$_" }
foreach ($s in @(Get-Service AudioSrv) + $others) { try { Start-Service $s -ErrorAction Stop } catch { "$_" } }
$new = Id
if ($new -and $new -ne $old) { exit 0 }
exit 1`

func restartAudio() error {
	had := defaultDeviceID() != ""
	var err error
	for try := 0; try < 2; try++ {
		var out []byte
		out, err = hidden(exec.Command(system32(`WindowsPowerShell\v1.0\powershell.exe`), "-NoProfile", "-NonInteractive", "-Command", restartScript)).CombinedOutput()
		if msg := strings.TrimSpace(string(out)); msg != "" {
			log.Println("restarting the audio service:", msg)
		}
		if err == nil && !had {
			return nil
		}
		// Don't leave before Windows has its playback device back.
		for i := 0; err == nil && i < 40; i++ {
			if defaultDeviceID() != "" {
				return nil
			}
			time.Sleep(250 * time.Millisecond)
		}
		log.Println("sound did not come back after restarting the audio service:", err)
	}
	if err == nil {
		err = errDevice
	}
	return err
}

// oldEngine: versions before 1.4 can't report whether they run on a device.
func oldEngine(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "DeviceSelector.exe"))
	return err != nil
}

// setupLog keeps what the admin helper did, for when something goes wrong.
func setupLog(dir string) string { return filepath.Join(dir, "Tonebench-setup.log") }

// installEngine downloads and silently installs Equalizer APO, or updates an older
// one, which keeps its settings and devices. Its installer ends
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
	detachAll()
	cmd := exec.Command(un)
	cmd.Dir = info.InstallDir
	// _?= makes it run in place, so waiting for it works. It must come last, unquoted.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `"` + un + `" /S _?=` + info.InstallDir}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	for i := 0; ; i++ {
		select {
		case <-done:
		case <-time.After(time.Second):
			if i == 15 { // showing a message nobody will see; the devices are already done
				_ = hidden(exec.Command(system32("taskkill.exe"), "/F", "/IM", "DeviceSelector.exe")).Run()
			}
			if i < 60 {
				continue
			}
			_ = cmd.Process.Kill()
			return errEngine
		}
		break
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
