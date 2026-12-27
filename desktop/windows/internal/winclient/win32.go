//go:build windows

package winclient

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"badseed.local/desktop/internal/desktop"
	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassExW    = user32.NewProc("RegisterClassExW")
	procCreateWindowExW     = user32.NewProc("CreateWindowExW")
	procDefWindowProcW      = user32.NewProc("DefWindowProcW")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
	procShowWindow          = user32.NewProc("ShowWindow")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procIsWindowVisible     = user32.NewProc("IsWindowVisible")
	procIsZoomed            = user32.NewProc("IsZoomed")
	procIsIconic            = user32.NewProc("IsIconic")
	procGetWindowPlacement  = user32.NewProc("GetWindowPlacement")
	procSetWindowPos        = user32.NewProc("SetWindowPos")
	procSetWindowLongPtrW   = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProcW     = user32.NewProc("CallWindowProcW")
	procRegisterHotKey      = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey    = user32.NewProc("UnregisterHotKey")
	procCreatePopupMenu     = user32.NewProc("CreatePopupMenu")
	procAppendMenuW         = user32.NewProc("AppendMenuW")
	procTrackPopupMenu      = user32.NewProc("TrackPopupMenu")
	procDestroyMenu         = user32.NewProc("DestroyMenu")
	procGetCursorPos        = user32.NewProc("GetCursorPos")
	procLoadImageW          = user32.NewProc("LoadImageW")
	procDestroyIcon         = user32.NewProc("DestroyIcon")
	procSendMessageW        = user32.NewProc("SendMessageW")
	procPostMessageW        = user32.NewProc("PostMessageW")
	procFindWindowW         = user32.NewProc("FindWindowW")
	procGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	procSetWindowTextW      = user32.NewProc("SetWindowTextW")
	procMessageBoxW         = user32.NewProc("MessageBoxW")
	procIsWindow            = user32.NewProc("IsWindow")
	procGetWindowThreadProc = user32.NewProc("GetWindowThreadProcessId")
	procAllowSetForeground  = user32.NewProc("AllowSetForegroundWindow")
	procGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	procSetTimer            = user32.NewProc("SetTimer")
	procKillTimer           = user32.NewProc("KillTimer")
	procRegisterWindowMsg   = user32.NewProc("RegisterWindowMessageW")
	procShellNotifyIconW    = shell32.NewProc("Shell_NotifyIconW")
	procShellExecuteW       = shell32.NewProc("ShellExecuteW")
	procSetAppUserModelID   = shell32.NewProc("SetCurrentProcessExplicitAppUserModelID")
	procCreateMutexW        = kernel32.NewProc("CreateMutexW")
	procCloseHandle         = kernel32.NewProc("CloseHandle")
	procGetModuleHandleW    = kernel32.NewProc("GetModuleHandleW")
)

const (
	wmNull      = 0x0000
	wmDestroy   = 0x0002
	wmClose     = 0x0010
	wmSize      = 0x0005
	wmSetIcon   = 0x0080
	wmTimer     = 0x0113
	wmHotKey    = 0x0312
	wmApp       = 0x8000
	wmTray      = wmApp + 1
	wmShowMain  = wmApp + 2
	wmUpdateUI  = wmApp + 3
	wmTrayTask  = wmApp + 4
	wmTestToast = wmApp + 5

	iconSmall = 0
	iconBig   = 1

	swHide         = 0
	swShowNormal   = 1
	swShowMaximize = 3
	swShow         = 5
	swRestore      = 9

	swpNoMove     = 0x0002
	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010

	gwlpWndProc = ^uintptr(3) // -4

	modAlt      = 0x0001
	modControl  = 0x0002
	modNoRepeat = 0x4000
	hotkeyID    = 0xB5D1

	imageIcon      = 1
	lrLoadFromFile = 0x0010
	lrDefaultSize  = 0x0040
	lrShared       = 0x8000

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004
	nifInfo    = 0x00000010
	nifShowTip = 0x00000080

	niifInfo    = 0x00000001
	niifWarning = 0x00000002
	niifNoSound = 0x00000010

	wmLButtonUp     = 0x0202
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205
	wmContextMenu   = 0x007B
	ninBalloonClick = 0x0405

	mfString    = 0x00000000
	mfPopup     = 0x00000010
	mfChecked   = 0x00000008
	mfSeparator = 0x00000800
	mfGrayed    = 0x00000001

	tpmLeftAlign   = 0x0000
	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020
	tpmReturnCmd   = 0x0100

	mbOK              = 0x00000000
	mbYesNo           = 0x00000004
	mbIconError       = 0x00000010
	mbIconQuestion    = 0x00000020
	mbIconWarning     = 0x00000030
	mbIconInformation = 0x00000040
	idYes             = 6

	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79
	smCXScreen        = 0
	smCYScreen        = 1

	errorAlreadyExists = 183

	swShowCommandNormal = 1
)

func boolToUintptr(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}

func utf16Ptr(s string) (*uint16, error) {
	return windows.UTF16PtrFromString(s)
}

func moduleHandle() uintptr {
	r, _, _ := procGetModuleHandleW.Call(0)
	return r
}

func getWindowPlacement(hwnd uintptr) (desktop.WindowPlacement, bool) {
	wp := desktop.WindowPlacement{Length: uint32(unsafe.Sizeof(desktop.WindowPlacement{}))}
	r, _, _ := procGetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&wp)))
	runtime.KeepAlive(&wp)
	return wp, r != 0
}

func setWindowPos(hwnd uintptr, x, y, w, h int) {
	_, _, _ = procSetWindowPos.Call(hwnd, 0, uintptr(int32(x)), uintptr(int32(y)), uintptr(int32(w)), uintptr(int32(h)), swpNoZOrder|swpNoActivate)
}

func resizeWindow(hwnd uintptr, w, h int) {
	_, _, _ = procSetWindowPos.Call(hwnd, 0, 0, 0, uintptr(int32(w)), uintptr(int32(h)), swpNoMove|swpNoZOrder|swpNoActivate)
}

func showWindow(hwnd uintptr, cmd int) bool {
	r, _, _ := procShowWindow.Call(hwnd, uintptr(cmd))
	return r != 0
}

func isWindowVisible(hwnd uintptr) bool {
	r, _, _ := procIsWindowVisible.Call(hwnd)
	return r != 0
}

func isZoomed(hwnd uintptr) bool {
	r, _, _ := procIsZoomed.Call(hwnd)
	return r != 0
}

func isIconic(hwnd uintptr) bool {
	r, _, _ := procIsIconic.Call(hwnd)
	return r != 0
}

func isWindow(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	r, _, _ := procIsWindow.Call(hwnd)
	return r != 0
}

func setForegroundWindow(hwnd uintptr) {
	_, _, _ = procSetForegroundWindow.Call(hwnd)
}

func postMessage(hwnd uintptr, msg uint32, wp, lp uintptr) {
	if hwnd == 0 {
		return
	}
	_, _, _ = procPostMessageW.Call(hwnd, uintptr(msg), wp, lp)
}

func sendMessage(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	r, _, _ := procSendMessageW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}

func setWindowText(hwnd uintptr, s string) {
	p, err := utf16Ptr(s)
	if err != nil {
		return
	}
	_, _, _ = procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(p)))
	runtime.KeepAlive(p)
}

func loadIconFromFile(path string, size int) uintptr {
	p, err := utf16Ptr(path)
	if err != nil {
		return 0
	}
	cx, cy := uintptr(size), uintptr(size)
	flags := uintptr(lrLoadFromFile)
	if size == 0 {
		flags |= lrDefaultSize
	}
	r, _, _ := procLoadImageW.Call(0, uintptr(unsafe.Pointer(p)), imageIcon, cx, cy, flags)
	runtime.KeepAlive(p)
	return r
}

func destroyIcon(h uintptr) {
	if h != 0 {
		_, _, _ = procDestroyIcon.Call(h)
	}
}

func shellExecute(hwnd uintptr, verb, target string) error {
	v, err := utf16Ptr(verb)
	if err != nil {
		return err
	}
	t, err := utf16Ptr(target)
	if err != nil {
		return err
	}
	r, _, _ := procShellExecuteW.Call(hwnd, uintptr(unsafe.Pointer(v)), uintptr(unsafe.Pointer(t)), 0, 0, swShowNormal)
	runtime.KeepAlive(v)
	runtime.KeepAlive(t)
	if r <= 32 {
		return fmt.Errorf("ShellExecuteW 返回 %d", r)
	}
	return nil
}

func messageBox(hwnd uintptr, title, text string, flags uint32) int {
	t, err := utf16Ptr(text)
	if err != nil {
		return 0
	}
	c, err := utf16Ptr(title)
	if err != nil {
		return 0
	}
	r, _, _ := procMessageBoxW.Call(hwnd, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), uintptr(flags))
	runtime.KeepAlive(t)
	runtime.KeepAlive(c)
	return int(r)
}

func registerHotkey(hwnd uintptr) bool {
	r, _, _ := procRegisterHotKey.Call(hwnd, hotkeyID, modControl|modAlt|modNoRepeat, 'B')
	return r != 0
}

func unregisterHotkey(hwnd uintptr) {
	_, _, _ = procUnregisterHotKey.Call(hwnd, hotkeyID)
}

func createHiddenHostWindow(className, title string, wndProc uintptr) (uintptr, error) {
	hinst := moduleHandle()
	cls, err := utf16Ptr(className)
	if err != nil {
		return 0, err
	}
	ttl, err := utf16Ptr(title)
	if err != nil {
		return 0, err
	}
	wc := desktop.WndClassEx{
		CbSize:        uint32(unsafe.Sizeof(desktop.WndClassEx{})),
		LpfnWndProc:   wndProc,
		HInstance:     hinst,
		LpszClassName: cls,
	}
	if r, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		// 类已存在时继续尝试创建窗口（重复运行同一进程内不会发生，但容错）。
		_ = r
	}
	hwnd, _, callErr := procCreateWindowExW.Call(
		0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(ttl)), 0,
		0, 0, 0, 0, 0, 0, hinst, 0,
	)
	runtime.KeepAlive(cls)
	runtime.KeepAlive(ttl)
	runtime.KeepAlive(&wc)
	if hwnd == 0 {
		return 0, fmt.Errorf("CreateWindowExW 失败：%v", callErr)
	}
	return hwnd, nil
}

func findHostWindow(className string) uintptr {
	cls, err := utf16Ptr(className)
	if err != nil {
		return 0
	}
	r, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(cls)), 0)
	runtime.KeepAlive(cls)
	return r
}

func createSingleInstanceMutex(name string) (windows.Handle, bool, error) {
	p, err := utf16Ptr(name)
	if err != nil {
		return 0, false, err
	}
	r, _, callErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(p)))
	runtime.KeepAlive(p)
	if r == 0 {
		return 0, false, fmt.Errorf("CreateMutexW 失败：%v", callErr)
	}
	already := false
	if callErr != nil && errors.Is(callErr, windows.Errno(errorAlreadyExists)) {
		already = true
	}
	return windows.Handle(r), already, nil
}

func closeHandle(h windows.Handle) {
	if h != 0 {
		_, _, _ = procCloseHandle.Call(uintptr(h))
	}
}

func registerWindowMessage(name string) uint32 {
	p, err := utf16Ptr(name)
	if err != nil {
		return 0
	}
	r, _, _ := procRegisterWindowMsg.Call(uintptr(unsafe.Pointer(p)))
	runtime.KeepAlive(p)
	return uint32(r)
}

func smMetric(index int) int {
	r, _, _ := procGetSystemMetrics.Call(uintptr(index))
	return int(int32(r))
}

func getCursorPos() desktop.Point {
	var pt desktop.Point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	runtime.KeepAlive(&pt)
	return pt
}

func createPopupMenu() uintptr {
	r, _, _ := procCreatePopupMenu.Call()
	return r
}

func appendMenu(menu uintptr, flags uintptr, id uintptr, text string) {
	if text == "" {
		_, _, _ = procAppendMenuW.Call(menu, flags, id, 0)
		return
	}
	p, err := utf16Ptr(text)
	if err != nil {
		return
	}
	_, _, _ = procAppendMenuW.Call(menu, flags, id, uintptr(unsafe.Pointer(p)))
	runtime.KeepAlive(p)
}

func trackPopupMenu(menu, hwnd uintptr, pt desktop.Point) int {
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	r, _, _ := procTrackPopupMenu.Call(menu, tpmReturnCmd|tpmRightButton|tpmLeftAlign|tpmBottomAlign, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
	postMessage(hwnd, wmNull, 0, 0)
	return int(r)
}

func destroyMenu(menu uintptr) {
	if menu != 0 {
		_, _, _ = procDestroyMenu.Call(menu)
	}
}

func shellNotifyIcon(action uint32, data *desktop.NotifyIconData) bool {
	data.CbSize = uint32(unsafe.Sizeof(desktop.NotifyIconData{}))
	r, _, _ := procShellNotifyIconW.Call(uintptr(action), uintptr(unsafe.Pointer(data)))
	runtime.KeepAlive(data)
	return r != 0
}

func foregroundWindow() uintptr {
	r, _, _ := procGetForegroundWindow.Call()
	return r
}

func allowSetForegroundForWindow(hwnd uintptr) {
	var pid uint32
	_, _, _ = procGetWindowThreadProc.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	runtime.KeepAlive(&pid)
	if pid != 0 {
		_, _, _ = procAllowSetForeground.Call(uintptr(pid))
	}
}

func setAppUserModelID(id string) {
	p, err := utf16Ptr(id)
	if err != nil {
		return
	}
	_, _, _ = procSetAppUserModelID.Call(uintptr(unsafe.Pointer(p)))
	runtime.KeepAlive(p)
}
