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

	// Wails устанавливает только ICON_SMALL. Панели задач нужна и ICON_BIG.
	const appIconResource = 3
	module, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
	if module != 0 {
		loadImage := user32.NewProc("LoadImageW")
		sendMessage := user32.NewProc("SendMessageW")
		getMetrics := user32.NewProc("GetSystemMetrics")
		const imageIcon, lrShared, wmSetIcon = 1, 0x8000, 0x0080
		for _, icon := range []struct {
			kind, widthMetric, heightMetric uintptr
		}{{0, 49, 50}, {1, 11, 12}} {
			width, _, _ := getMetrics.Call(icon.widthMetric)
			height, _, _ := getMetrics.Call(icon.heightMetric)
			handle, _, _ := loadImage.Call(module, appIconResource, imageIcon, width, height, lrShared)
			if handle != 0 {
				sendMessage.Call(hwnd, wmSetIcon, icon.kind, handle)
			}
		}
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
