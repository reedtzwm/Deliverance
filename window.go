package main

import (
	"context"
	"unsafe"

	"golang.org/x/sys/windows"
)

const windowClassName = "DZapretMainWindow"

// Windows 11 округляет окно средствами DWM, включая его рамку.
func roundWindow(_ context.Context) {
	user32 := windows.NewLazySystemDLL("user32.dll")
	className, _ := windows.UTF16PtrFromString(windowClassName)
	hwnd, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(className)), 0)
	if hwnd == 0 {
		return
	}

	var pid uint32
	user32.NewProc("GetWindowThreadProcessId").Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid != windows.GetCurrentProcessId() {
		return
	}

	const dwmWindowCornerPreference = 33
	corner := uint32(2) // DWMWCP_ROUND
	setAttribute := windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
	setAttribute.Call(
		hwnd, dwmWindowCornerPreference, uintptr(unsafe.Pointer(&corner)), unsafe.Sizeof(corner),
	)

	// Внешняя обводка DWM следует за системным радиусом и масштабированием.
	const dwmBorderColor = 34
	borderColor := uint32(0x003b4a75) // COLORREF: #754a3b
	setAttribute.Call(hwnd, dwmBorderColor, uintptr(unsafe.Pointer(&borderColor)), unsafe.Sizeof(borderColor))
}
