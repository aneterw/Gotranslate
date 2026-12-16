// Windows 剪貼板輔助。截圖走内建路徑（screenshot_windows.go），
// 不再啟動 Windows 剪取工具。
package app

// GetClipboardText 讀取剪貼板文字（Win32 API，不彈視窗）。
func (a *App) GetClipboardText() (string, error) {
	return getClipboardTextWin()
}

// SetClipboardText 寫入剪貼板（Win32 API，不彈視窗）。
func (a *App) SetClipboardText(text string) error {
	return setClipboardTextWin(text)
}
