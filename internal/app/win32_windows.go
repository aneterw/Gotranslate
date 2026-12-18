//go:build windows

// Win32 輔助：置頂（SetWindowPos）與視窗圖示（LoadImage）。
// Wails v2.11 的 options.App 沒有 Icon 欄位；視窗圖示改在 wails.json 的
// "devserverurl"/資源檔走 -H windowsgui 的 .syso 嵌入。這裡提供 API 供
// 執行期切換圖示與置頂。
package app

import (
	"log"
	"os"
	"syscall"
	"time"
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

// =====================================================================
// 主視窗 HWND 輔助（截圖/顯示流程用）：
// FindWindowW 依標題找不可靠（找不到→Win32 全落空→視窗鎖死工具列），
// 改 PID 掃描：EnumWindows＋GetWindowThreadProcessId＝本程序 PID，
// 本程只有一支 Wails 頂層視窗，可靠。
// =====================================================================

var (
	procFindWindowW        = user32.NewProc("FindWindowW")
	procIsIconic           = user32.NewProc("IsIconic")
	procGetWindowPlacement = user32.NewProc("GetWindowPlacement")
	procGetWindowRect      = user32.NewProc("GetWindowRect")
	procShowWindow         = user32.NewProc("ShowWindow")
	procSetForegroundWin   = user32.NewProc("SetForegroundWindow")
	procEnumWindows        = user32.NewProc("EnumWindows")
	procGetWTPID           = user32.NewProc("GetWindowThreadProcessId")
	procGetWindowTextW     = user32.NewProc("GetWindowTextW")
)

// Win32 ShowWindow 旗標（nCmdShow）。
const (
	swHide    = 0
	swNormal  = 1 // SW_SHOWNORMAL：以目前大小位置顯示（對最小化視窗無效！）
	swRestore = 9 // SW_RESTORE：還原到正常大小＋顯示（最小化/隱藏都能救回來）
)

// windowPlacement 是 Win32 WINDOWPLACEMENT（44 bytes）。
type windowPlacement struct {
	Size     uint32
	ShowCmd  uint32
	Flags    uint32
	RcNormal RECT
	RcMin    RECT
	RcMax    RECT
}

// mainWindowTitle 是 Wails 視窗標題（main.go options.Title）。
// PID 掃描時用以過濾 GDI+/IME helper 視窗，只認主視窗。
const mainWindowTitle = "GoTranslate"

// findMainHwnd 回傳本程序主視窗 HWND（PID＋標題雙重過濾，EnumWindows 掃描）。
// 視窗建前找不到＝0，不許快取 0（下次呼叫重掃；舊版 sync.Once 快取 0
// 是「視窗鎖死叫不出」的根因之一）。
var mainHwndCache uintptr

// enumWindowsProc 是 EnumWindows 回調（C 風格，非 closure——NewCallback 限制）。
var (
	enumCBAddr uintptr
	enumPID    uint32
	enumFound  uintptr
)

func enumWindowsProc(hwnd, lparam uintptr) uintptr {
	var pid uint32
	procGetWTPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid != enumPID {
		return 1
	}
	// 標題須是 "GoTranslate"（排除 GDI+ Window、Default IME、MSCTFIME UI 等 helper）
	buf := make([]uint16, 128)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), 128)
	if syscall.UTF16ToString(buf) != mainWindowTitle {
		return 1
	}
	enumFound = hwnd
	return 0 // 找到，停止列舉
}

func findMainHwnd() uintptr {
	if mainHwndCache != 0 {
		return mainHwndCache
	}
	enumPID = uint32(os.Getpid())
	enumFound = 0
	if enumCBAddr == 0 {
		enumCBAddr = syscall.NewCallback(enumWindowsProc)
	}
	procEnumWindows.Call(enumCBAddr, 0)
	if enumFound != 0 {
		mainHwndCache = enumFound
		log.Printf("[win32] findMainHwnd pid=%d hwnd=%d", enumPID, enumFound)
	} else {
		log.Printf("[win32] findMainHwnd pid=%d 尚未找到主視窗（稍後重試）", enumPID)
	}
	return mainHwndCache
}

// isMinimised 主視窗是否最小化。
func isMinimised() bool {
	h := findMainHwnd()
	if h == 0 {
		return false
	}
	r, _, _ := procIsIconic.Call(h)
	return r != 0
}

// normalWindowRect 回傳視窗「正常（非最小化）」位置＋大小（物理像素）。
// 非最小化直接 GetWindowRect（目前實際值）；最小化中回 rcNormal（最小化前位置）。
// 量測為 0（視窗尚未建好／Wails 沒存 rcNormal）時 ok=false，呼叫端落回 Wails。
func normalWindowRect() (x, y, w, h int, ok bool) {
	hwnd := findMainHwnd()
	if hwnd == 0 {
		return 0, 0, 0, 0, false
	}
	if !isMinimised() {
		var rct RECT
		if r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rct))); r == 0 {
			return 0, 0, 0, 0, false
		}
		w, h = int(rct.Right-rct.Left), int(rct.Bottom-rct.Top)
		if w <= 0 || h <= 0 {
			return 0, 0, 0, 0, false
		}
		return int(rct.Left), int(rct.Top), w, h, true
	}
	var wp windowPlacement
	wp.Size = uint32(unsafe.Sizeof(wp))
	if r, _, _ := procGetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&wp))); r == 0 {
		return 0, 0, 0, 0, false
	}
	w, h = int(wp.RcNormal.Right-wp.RcNormal.Left), int(wp.RcNormal.Bottom-wp.RcNormal.Top)
	if w <= 0 || h <= 0 {
		return 0, 0, 0, 0, false // rcNormal 未填（從未 resize 過的視窗）：交呼叫端落回 Wails
	}
	return int(wp.RcNormal.Left), int(wp.RcNormal.Top), w, h, true
}

// setMainWindowSizePhysical 用 Win32 SetWindowPos 直接移動/縮放主視窗
//（物理像素）——隱藏/最小化中也可即時生效。成功回 true（GetWindowRect 驗證）。
func setMainWindowSizePhysical(x, y, w, h int) bool {
	hwnd := findMainHwnd()
	if hwnd == 0 {
		return false
	}
	_, _, _ = procSetWindowPos.Call(
		hwnd, 0,
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		swpNoZOrder)
	var rct RECT
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rct)))
	return rct.Right-rct.Left == int32(w) && rct.Bottom-rct.Top == int32(h)
}

// showMainWin32 顯示主視窗：最小化中用 SW_RESTORE（救回正常尺寸位置），
// 非最小化用 SW_SHOWNORMAL（只顯示、保留目前位置大小）。再 SetForegroundWindow 置前。
// HWND 取不到回 false（呼叫端落回 Wails）。
func showMainWin32() bool {
	hwnd := findMainHwnd()
	if hwnd == 0 {
		return false
	}
	cmd := swNormal
	if isMinimised() {
		cmd = swRestore // 最小化：還原到 rcNormal（最小化前位置）
	}
	procShowWindow.Call(hwnd, uintptr(cmd))
	procSetForegroundWin.Call(hwnd)
	return true
}

// hideMainWin32 隱藏主視窗（Win32 SW_HIDE）——托盤選單 handler 跑在 systray
// 訊息執行緒，絕不能在該執行緒碰 Wails/WebView2 COM（跨執行緒 COM 死鎖會把
// systray 執行緒卡死，之後右鍵永遠彈不出選單，2026-12-18 事故）。
// 同程序內對主視窗 Send/PostMessage 非同步、不阻塞。
func hideMainWin32() bool {
	hwnd := findMainHwnd()
	if hwnd == 0 {
		return false
	}
	procShowWindow.Call(hwnd, swHide)
	return true
}

// restoreFromMinimise 主視窗最小化/隱藏時先還原＋顯示（截圖流程前置：
// 最小化視窗 resize/量測全無效，SW_RESTORE 才能救回來）。
func restoreFromMinimise() {
	hwnd := findMainHwnd()
	if hwnd == 0 {
		return
	}
	procShowWindow.Call(hwnd, swRestore)
	time.Sleep(150 * time.Millisecond) // 等還原落地再量測/resize
}

// SetWindowIconFromBytes 執行期把 ico 內容設成視窗圖示（WM_SETICON，
// 大/小各一次）——標題列與工作列都會更新。免靠 embed 資源鏈結
// （那條路在此環境失效，2026-12-17 工作列無圖示回歸）。
// 暫存 ico 寫到 %TEMP 再 LoadImageW，用完刪。成功回 true。
func setWindowIconFromBytes(icoBytes []byte) bool {
	hwnd := findMainHwnd()
	if hwnd == 0 || len(icoBytes) == 0 {
		return false
	}
	tmp, err := os.CreateTemp("", "gt_ico_*.ico")
	if err != nil {
		return false
	}
	defer os.Remove(tmp.Name())
	if _, werr := tmp.Write(icoBytes); werr != nil {
		tmp.Close()
		return false
	}
	tmp.Close()
	load := user32.NewProc("LoadImageW")
	procSendMessage := user32.NewProc("SendMessageW")
	const (
		imageIconType      = 1
		lrLoadFromFileFlag = 0x0010
		wmSetIcon          = 0x0080 // WM_SETICON
		icSmall            = 0
		icBig              = 1
	)
	pathPtr := unsafe.Pointer(syscall.StringToUTF16Ptr(tmp.Name()))
	hSmall, _, _ := load.Call(0, uintptr(pathPtr), imageIconType, 32, 32, lrLoadFromFileFlag)
	hBig, _, _ := load.Call(0, uintptr(pathPtr), imageIconType, 48, 48, lrLoadFromFileFlag)
	if hSmall == 0 && hBig == 0 {
		log.Printf("[icon] LoadImageW 失敗（path=%s）", tmp.Name())
		return false
	}
	procSendMessage.Call(hwnd, wmSetIcon, icSmall, hSmall)
	procSendMessage.Call(hwnd, wmSetIcon, icBig, hBig)
	log.Printf("[icon] WM_SETICON 完成（small=%d big=%d）", hSmall, hBig)
	return true
}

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
