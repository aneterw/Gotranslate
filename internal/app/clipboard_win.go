//go:build windows

// Win32 剪貼板操作：直接使用 user32/kernel32 API，不開 PowerShell 子進程，
// 避免 windowsgui 程式短暫彈出主控台視窗。
package app

import (
	"fmt"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

const cfUnicodeText = 13

var (
	clipUser32   = syscall.NewLazyDLL("user32.dll")
	clipKernel32 = syscall.NewLazyDLL("kernel32.dll")

	procOpenClipboard    = clipUser32.NewProc("OpenClipboard")
	procCloseClipboard   = clipUser32.NewProc("CloseClipboard")
	procEmptyClipboard   = clipUser32.NewProc("EmptyClipboard")
	procSetClipboardData = clipUser32.NewProc("SetClipboardData")
	procGetClipboardData = clipUser32.NewProc("GetClipboardData")
	procGlobalAlloc      = clipKernel32.NewProc("GlobalAlloc")
	procGlobalFree       = clipKernel32.NewProc("GlobalFree")
	procGlobalLock       = clipKernel32.NewProc("GlobalLock")
	procGlobalUnlock     = clipKernel32.NewProc("GlobalUnlock")
	procGlobalSize       = clipKernel32.NewProc("GlobalSize")
)

// getClipboardTextWin 用 Win32 API 讀取 Unicode 文字。
func getClipboardTextWin() (string, error) {
	r, _, _ := procOpenClipboard.Call(0)
	if r == 0 {
		return "", fmt.Errorf("OpenClipboard 失敗: %v", syscall.GetLastError())
	}
	defer procCloseClipboard.Call()

	h, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return "", fmt.Errorf("剪貼板沒有文字")
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		return "", fmt.Errorf("GlobalLock 失敗")
	}
	size, _, _ := procGlobalSize.Call(h)
	defer procGlobalUnlock.Call(h)

	buf := unsafe.Slice((*uint16)(unsafe.Pointer(p)), int(size)/2)
	return string(utf16.Decode(buf)), nil
}

// setClipboardTextWin 用 Win32 API 寫入 Unicode 文字。
func setClipboardTextWin(text string) error {
	if text == "" {
		return nil
	}
	r, _, _ := procOpenClipboard.Call(0)
	if r == 0 {
		return fmt.Errorf("OpenClipboard 失敗: %v", syscall.GetLastError())
	}
	defer procCloseClipboard.Call()

	r, _, _ = procEmptyClipboard.Call()
	if r == 0 {
		return fmt.Errorf("EmptyClipboard 失敗")
	}

	u16 := utf16.Encode([]rune(text))
	h, _, _ := procGlobalAlloc.Call(0x0002, uintptr((len(u16)+1)*2)) // GMEM_MOVEABLE
	if h == 0 {
		return fmt.Errorf("GlobalAlloc 失敗")
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		procGlobalFree.Call(h)
		return fmt.Errorf("GlobalLock 失敗")
	}
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(p)), len(u16)+1), append(u16, 0))
	procGlobalUnlock.Call(h)

	r, _, _ = procSetClipboardData.Call(cfUnicodeText, h)
	if r == 0 {
		procGlobalFree.Call(h)
		return fmt.Errorf("SetClipboardData 失敗")
	}
	return nil
}
