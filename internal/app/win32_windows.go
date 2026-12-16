//go:build windows

// Win32 輔助：置頂（SetWindowPos）與視窗圖示（LoadImage）。
// Wails v2.11 的 options.App 沒有 Icon 欄位；視窗圖示改在 wails.json 的
// "devserverurl"/資源檔走 -H windowsgui 的 .syso 嵌入。這裡提供 API 供
// 執行期切換圖示與置頂。
package app

import (
	"syscall"
	"unsafe"
)

var (
	user32    = syscall.NewLazyDLL("user32.dll")
	procSetWindowPos   = user32.NewProc("SetWindowPos")
	procGetForegroundWin = user32.NewProc("GetForegroundWindow")
)

const (
	hwndTopMost   = ^uintptr(0)
	hwndNotTopMost = ^uintptr(1)
	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010
)

// SetWindowTopmost 把指定句柄的視窗設為置頂/取消置頂。
func SetWindowTopmost(h syscall.Handle, on bool) bool {
	target := hwndNotTopMost
	if on {
		target = hwndTopMost
	}
	ret, _, _ := procSetWindowPos.Call(
		uintptr(h), target,
		0, 0, 0, 0,
		uintptr(swpNoZOrder|swpNoActivate),
	)
	return ret != 0
}

// GetMainWindowHandle 回傳目前前台視窗句柄。
func GetMainWindowHandle() uintptr {
	ret, _, _ := procGetForegroundWin.Call()
	return ret
}

var _ = unsafe.Pointer(nil)
