package main

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// singleInstance holds a named mutex while this tray runs. It reports false
// when another copy already holds it.
func singleInstance() bool {
	name, _ := windows.UTF16PtrFromString(`Local\FarmchestraTray`)
	_, err := windows.CreateMutex(nil, false, name)
	return err != windows.ERROR_ALREADY_EXISTS
}

// findProcesses lists the ids of running processes with this image file
// name (for example farmchestra-server.exe).
func findProcesses(image string) []uint32 {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	var ids []uint32
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), image) {
			ids = append(ids, e.ProcessID)
		}
	}
	return ids
}

// findProcessesAt lists the ids of running processes started from exactly
// this program file: copies of Farmchestra in other folders (a portable copy
// next to an installed one) are left alone.
func findProcessesAt(path string) []uint32 {
	want, err := filepath.Abs(path)
	if err != nil {
		return nil
	}
	var ids []uint32
	for _, id := range findProcesses(filepath.Base(path)) {
		if p, err := processPath(id); err == nil && strings.EqualFold(filepath.Clean(p), filepath.Clean(want)) {
			ids = append(ids, id)
		}
	}
	return ids
}

// processPath is the full path of a running process's program file.
func processPath(id uint32) (string, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, id)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return "", err
	}
	return windows.UTF16ToString(buf[:n]), nil
}

// killProcess ends a process at once.
func killProcess(id uint32) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, id)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.TerminateProcess(h, 1)
}

// startHidden starts a program without a console window, detached from the
// tray: it keeps running when the tray quits.
func startHidden(cmd *exec.Cmd) error {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow | windows.CREATE_NEW_PROCESS_GROUP,
	}
	return cmd.Start()
}

// openShell opens a web address, file or folder the way Explorer would.
func openShell(target string) {
	verb, _ := windows.UTF16PtrFromString("open")
	t, _ := windows.UTF16PtrFromString(target)
	_ = windows.ShellExecute(0, verb, t, nil, nil, windows.SW_SHOWNORMAL)
}

// ask shows a Yes/No question and reports Yes.
func ask(title, text string) bool {
	const mbYesNo, mbIconQuestion, mbTopmost, idYes = 0x4, 0x20, 0x40000, 6
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(text)
	r, _ := windows.MessageBox(0, m, t, mbYesNo|mbIconQuestion|mbTopmost)
	return r == idYes
}

// tell shows a message.
func tell(title, text string) {
	const mbIconInfo, mbTopmost = 0x40, 0x40000
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(text)
	_, _ = windows.MessageBox(0, m, t, mbIconInfo|mbTopmost)
}

// createShortcut puts a shortcut that starts this tray on the desktop.
func createShortcut(exe, icon, args string) (string, error) {
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	script := strings.Join([]string{
		"$ErrorActionPreference = 'Stop'",
		"$desk = [Environment]::GetFolderPath('Desktop')",
		"$path = Join-Path $desk 'Farmchestra.lnk'",
		"$s = (New-Object -ComObject WScript.Shell).CreateShortcut($path)",
		"$s.TargetPath = " + q(exe),
		"$s.Arguments = " + q(args),
		"$s.WorkingDirectory = " + q(filepath.Dir(exe)),
		"$s.IconLocation = " + q(icon+",0"),
		"$s.Description = 'Start Farmchestra (print farm server and tray)'",
		"$s.Save()",
		"Write-Output $path",
	}, "; ")
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	done := make(chan struct{})
	var out []byte
	var err error
	go func() { out, err = cmd.CombinedOutput(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		return "", fmt.Errorf("powershell did not finish")
	}
	if err != nil {
		return "", fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

const (
	runKey   = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValue = "Farmchestra"
	// oldRunValue is the name used before the rename to Farmchestra.
	oldRunValue = "FarmManager"
)

// migrateAutostart moves a "Start with Windows" entry made under the old
// name to the new one (same choice, this program's command).
func migrateAutostart(command string) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	if _, _, err := k.GetStringValue(oldRunValue); err != nil {
		return
	}
	if err := k.SetStringValue(runValue, command); err == nil {
		_ = k.DeleteValue(oldRunValue)
	}
}

// autostartOn reports whether Windows starts the tray at sign-in.
func autostartOn() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue(runValue)
	return err == nil
}

// setAutostart makes Windows start the tray at sign-in (command = the
// program and its arguments), or stops it.
func setAutostart(on bool, command string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if on {
		return k.SetStringValue(runValue, command)
	}
	if err := k.DeleteValue(runValue); err != nil && err != registry.ErrNotExist {
		return err
	}
	return nil
}
