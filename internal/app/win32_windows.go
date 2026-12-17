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
	procMonitorFromWindow = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfo    = user32.NewProc("GetMonitorInfoW")
	procGetDpiForWindow   = user32.NewProc("GetDpiForWindow")
	procGetSystemMetricsForDpi = user32.NewProc("GetSystemMetricsForDpi")
	procGetDpiForSystem   = user32.NewProc("GetDpiForSystem")
)

// RECT 是 Win32 矩形。
type RECT struct {
	Left, Top, Right, Bottom int32
}

// monitorInfoEx 是 GetMonitorInfoW 的 MONITORINFOEX 結構。
type monitorInfoEx struct {
	CbSize       uint32
	RcMonitor    RECT
	RcWork       RECT
	DwFlags      uint32
	SzDeviceName [32]uint16
}

const (
	smCyWork = 4 // GetSystemMetrics 的可用區域高度
	mfwPrimary = 2 // MonitorFromWindow flag：找不到時落回主顯示器
)

// workAreaLogicalHeight 回傳「螢幕可用區域」高度（扣除工作列，邏輯像素，
// 與 Wails/JS 的尺寸單位一致）：
//  1. 試取視窗所在顯示器的 work area（MonitorFromWindow + GetMonitorInfoW）
//  2. 失敗落回主顯示器（GetSystemMetricsForDpi）
// 物理像素依 DPI 換算成 96 基準的邏輯像素。全取不到回 0（呼叫端不設限）。
func workAreaLogicalHeight() int {
	hwnd := GetMainWindowHandle()

	// DPI：視窗 DPI（前台視窗不是本視窗時仍合理，同機多視窗 DPI 多半相同），
	// 取不到用系統 DPI，再取不到視同 96（100% 縮放）。
	var dpi uint32
	if r, _, _ := procGetDpiForWindow.Call(uintptr(hwnd)); r != 0 {
		dpi = uint32(r)
	}
	if dpi == 0 {
		if r, _, _ := procGetDpiForSystem.Call(); r != 0 {
			dpi = uint32(r)
		} else {
			dpi = 96
		}
	}

	// 路徑 1：視窗所在顯示器的 work area
	if hwnd != 0 {
		mon, _, _ := procMonitorFromWindow.Call(uintptr(hwnd), mfwPrimary)
		if mon != 0 {
			var mi monitorInfoEx
			mi.CbSize = uint32(unsafe.Sizeof(mi))
			ok, _, _ := procGetMonitorInfo.Call(mon, uintptr(unsafe.Pointer(&mi)))
			if ok != 0 {
				phys := int(mi.RcWork.Bottom - mi.RcWork.Top)
				if phys > 0 {
					return int(float64(phys)*96/float64(dpi) + 0.5)
				}
			}
		}
	}

	// 路徑 2：主顯示器 work area
	if phys, _, _ := procGetSystemMetricsForDpi.Call(smCyWork, uintptr(dpi)); phys != 0 {
		return int(float64(phys)*96/float64(dpi) + 0.5)
	}
	return 0
}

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
