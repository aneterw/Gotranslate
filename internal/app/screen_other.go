//go:build !windows

package app

import "fmt"

// workAreaLogicalHeight：非 Windows 平台不設限（回 0）。
func workAreaLogicalHeight() int {
	return 0
}

// Win32 視窗輔助的非 Windows no-op（截圖流程跨平台可編譯）。
func isMinimised() bool                              { return false }
func normalWindowRect() (int, int, int, int, bool)    { return 0, 0, 0, 0, false }
func setMainWindowSizePhysical(int, int, int, int) bool { return false }
func showMainWin32() bool                             { return false }
func hideMainWin32() bool                              { return false }
func restoreFromMinimise()                            {}
func setWindowIconFromBytes([]byte) bool              { return false }

// 截圖輔助的非 Windows no-op。
func VirtualScreenBounds() (int, int, int, int) {
	return 0, 0, 0, 0
}
func captureVirtualScreenPNG() (string, int, int, int, int, error) {
	return "", 0, 0, 0, 0, fmt.Errorf("非 Windows 平台")
}
func captureScreenPNG() (string, int, int, error) {
	return "", 0, 0, fmt.Errorf("非 Windows 平台")
}
func DisplayBounds() (int, int, int, int) {
	return 0, 0, 0, 0
}
