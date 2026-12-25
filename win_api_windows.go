package main

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"unsafe"
)

func sysdll(n string) *syscall.LazyDLL { // только из System32, чтобы рядом нельзя было подложить чужую DLL
	return syscall.NewLazyDLL(filepath.Join(os.Getenv("SystemRoot"), "System32", n))
}

var (
	user32   = sysdll("user32.dll")
	kernel32 = sysdll("kernel32.dll")
	gdi32    = sysdll("gdi32.dll")
	shell32  = sysdll("shell32.dll")
	ole32    = sysdll("ole32.dll")
	oleacc   = sysdll("oleacc.dll")
	oleaut32 = sysdll("oleaut32.dll")
	winmm    = sysdll("winmm.dll")
	advapi32 = sysdll("advapi32.dll")

	pSetWindowsHookEx     = user32.NewProc("SetWindowsHookExW")
	pCallNextHookEx       = user32.NewProc("CallNextHookEx")
	pUnhookWindowsHookEx  = user32.NewProc("UnhookWindowsHookEx")
	pGetMessage           = user32.NewProc("GetMessageW")
	pPeekMessage          = user32.NewProc("PeekMessageW")
	pTranslateMessage     = user32.NewProc("TranslateMessage")
	pDispatchMessage      = user32.NewProc("DispatchMessageW")
	pPostMessage          = user32.NewProc("PostMessageW")
	pPostQuitMessage      = user32.NewProc("PostQuitMessage")
	pSendInput            = user32.NewProc("SendInput")
	pGetAsyncKeyState     = user32.NewProc("GetAsyncKeyState")
	pGetKeyState          = user32.NewProc("GetKeyState")
	pToUnicodeEx          = user32.NewProc("ToUnicodeEx")
	pGetKeyboardLayout    = user32.NewProc("GetKeyboardLayout")
	pGetKeyboardLayoutLst = user32.NewProc("GetKeyboardLayoutList")
	pGetForegroundWindow  = user32.NewProc("GetForegroundWindow")
	pSetForegroundWindow  = user32.NewProc("SetForegroundWindow")
	pShowWindow           = user32.NewProc("ShowWindow")
	pFindWindow           = user32.NewProc("FindWindowW")
	pGetWindowThreadPID   = user32.NewProc("GetWindowThreadProcessId")
	pGetGUIThreadInfo     = user32.NewProc("GetGUIThreadInfo")
	pGetClassName         = user32.NewProc("GetClassNameW")
	pGetWindowLongPtr     = user32.NewProc("GetWindowLongPtrW")
	pGetWindowRect        = user32.NewProc("GetWindowRect")
	pClientToScreen       = user32.NewProc("ClientToScreen")
	pMonitorFromWindow    = user32.NewProc("MonitorFromWindow")
	pGetMonitorInfo       = user32.NewProc("GetMonitorInfoW")
	pRegisterClassEx      = user32.NewProc("RegisterClassExW")
	pCreateWindowEx       = user32.NewProc("CreateWindowExW")
	pDefWindowProc        = user32.NewProc("DefWindowProcW")
	pUpdateLayeredWindow  = user32.NewProc("UpdateLayeredWindow")
	pGetDC                = user32.NewProc("GetDC")
	pReleaseDC            = user32.NewProc("ReleaseDC")
	pCreatePopupMenu      = user32.NewProc("CreatePopupMenu")
	pAppendMenu           = user32.NewProc("AppendMenuW")
	pTrackPopupMenu       = user32.NewProc("TrackPopupMenu")
	pDestroyMenu          = user32.NewProc("DestroyMenu")
	pGetCursorPos         = user32.NewProc("GetCursorPos")
	pLoadIcon             = user32.NewProc("LoadIconW")
	pRegisterWindowMsg    = user32.NewProc("RegisterWindowMessageW")
	pSetDpiCtx            = user32.NewProc("SetProcessDpiAwarenessContext")
	pMessageBox           = user32.NewProc("MessageBoxW")

	pCreateMutex    = kernel32.NewProc("CreateMutexW")
	pOpenProcess    = kernel32.NewProc("OpenProcess")
	pCloseHandle    = kernel32.NewProc("CloseHandle")
	pQueryImageName = kernel32.NewProc("QueryFullProcessImageNameW")
	pGetModule      = kernel32.NewProc("GetModuleHandleW")
	pCreateEvent    = kernel32.NewProc("CreateEventW")
	pWaitForSingle  = kernel32.NewProc("WaitForSingleObject")

	pCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	pDeleteDC           = gdi32.NewProc("DeleteDC")
	pCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	pSelectObject       = gdi32.NewProc("SelectObject")
	pDeleteObject       = gdi32.NewProc("DeleteObject")
	pCreateFont         = gdi32.NewProc("CreateFontW")
	pSetTextColor       = gdi32.NewProc("SetTextColor")
	pSetBkMode          = gdi32.NewProc("SetBkMode")
	pTextOut            = gdi32.NewProc("TextOutW")
	pGetTextExtent      = gdi32.NewProc("GetTextExtentPoint32W")

	pShellNotifyIcon = shell32.NewProc("Shell_NotifyIconW")
	pUserNotifState  = shell32.NewProc("SHQueryUserNotificationState")
	pShellExecute    = shell32.NewProc("ShellExecuteW")

	pCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	pCoCreateInstance = ole32.NewProc("CoCreateInstance")
	pCoTaskMemFree    = ole32.NewProc("CoTaskMemFree")
	pAccFromWindow    = oleacc.NewProc("AccessibleObjectFromWindow")
	pSysFreeString    = oleaut32.NewProc("SysFreeString")
	pSysStringLen     = oleaut32.NewProc("SysStringLen")

	pWaveOutOpen    = winmm.NewProc("waveOutOpen")
	pWaveOutPrepare = winmm.NewProc("waveOutPrepareHeader")
	pWaveOutWrite   = winmm.NewProc("waveOutWrite")
	pWaveOutClose   = winmm.NewProc("waveOutClose")
	pWaveOutReset   = winmm.NewProc("waveOutReset")
	pWaveOutUnprep  = winmm.NewProc("waveOutUnprepareHeader")

	pRegSetKeyValue    = advapi32.NewProc("RegSetKeyValueW")
	pRegGetValue       = advapi32.NewProc("RegGetValueW")
	pRegDeleteKeyValue = advapi32.NewProc("RegDeleteKeyValueW")
)

type point struct{ x, y int32 }
type rect struct{ l, t, r, b int32 }
type size struct{ w, h int32 }
type msgT struct {
	hwnd   uintptr
	msg    uint32
	wp, lp uintptr
	time   uint32
	pt     point
	priv   uint32
}
type kbdll struct {
	vk, scan, flags, time uint32
	extra                 uintptr
}
type guiThreadInfo struct {
	size, flags                                   uint32
	active, focus, capture, menu, moveSize, caret uintptr
	rc                                            rect
}
type keyInput struct { // INPUT для x64: 40 байт
	typ   uint32
	_     uint32
	vk    uint16
	scan  uint16
	flags uint32
	time  uint32
	_     uint32
	extra uintptr
	_     [8]byte
}
type monitorInfo struct {
	size      uint32
	mon, work rect
	flags     uint32
}
type wndClassEx struct {
	size, style            uint32
	proc                   uintptr
	clsExtra, wndExtra     int32
	inst, icon, cur, brush uintptr
	menu, name             *uint16
	iconSm                 uintptr
}

func u16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

// ring удерживает недавно переданные в Windows указатели: объект уходит в кучу (адрес не сдвинется)
// и не будет собран, пока идёт системный вызов.
var (
	ring  [2048]unsafe.Pointer
	ringN atomic.Uint32
)

func ptr[T any](p *T) uintptr {
	atomic.StorePointer(&ring[ringN.Add(1)%2048], unsafe.Pointer(p))
	return uintptr(unsafe.Pointer(p))
}

func call(p *syscall.LazyProc, a ...uintptr) uintptr {
	r, _, _ := p.Call(a...)
	return r
}

type guid struct {
	a    uint32
	b, c uint16
	d    [8]byte
}

// com вызывает метод n из таблицы COM-объекта.
func com(obj uintptr, n int, a ...uintptr) uintptr {
	vt := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Pointer(vt + uintptr(n)*8))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, a...)...)
	return r
}

func release(obj uintptr) {
	if obj != 0 {
		com(obj, 2)
	}
}

func failed(hr uintptr) bool { return int32(hr) < 0 }

func createCOM(clsid, iid *guid) uintptr {
	var o uintptr
	if failed(call(pCoCreateInstance, ptr(clsid), 0, 1|4, ptr(iid), ptr(&o))) {
		return 0
	}
	return o
}
