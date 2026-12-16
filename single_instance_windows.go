//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

const errAlreadyExists = 183 // ERROR_ALREADY_EXISTS

// singleInstanceMutex 持有 Global 命名 mutex 句柄（存活至行程結束）。
var singleInstanceMutex syscall.Handle

// acquireSingleInstance 搶單實例鎖。Wails/WebView2 兩支實例會共寫同一個
// 使用者資料目錄：後開的實例頁面載入不了，看起來像「所有按鈕沒反應」。
// 重複啟動時彈提示並回傳 false。
func acquireSingleInstance() bool {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	proc := kernel32.NewProc("CreateMutexW")
	if proc == nil {
		return true // 取不到程序就放行，維持原行為
	}
	namePtr, _ := syscall.UTF16PtrFromString(`Global\GoTranslate_SingleInstance`)
	// CreateMutexW(NULL, TRUE, name)：命名 mutex 已存在（另一支在跑）時
	// GetLastError() = ERROR_ALREADY_EXISTS (183)。
	h, _, lastErr := proc.Call(0, 1, uintptr(unsafe.Pointer(namePtr)))
	if h == 0 {
		return true // 建立失敗就放行
	}
	if lastErr == syscall.Errno(errAlreadyExists) {
		_ = syscall.CloseHandle(syscall.Handle(h))
		showAlreadyRunning()
		return false
	}
	singleInstanceMutex = syscall.Handle(h)
	return true
}

func showAlreadyRunning() {
	user32 := syscall.NewLazyDLL("user32.dll")
	proc := user32.NewProc("MessageBoxW")
	if proc == nil {
		return
	}
	msgPtr, _ := syscall.UTF16PtrFromString("GoTranslate 已在執行中，這個重複啟動的視窗已關閉。\n若原視窗也沒反應，請在工作管理員結束所有 gotranslate 行程後再重開。")
	titlePtr, _ := syscall.UTF16PtrFromString("GoTranslate")
	proc.Call(0, uintptr(unsafe.Pointer(msgPtr)), uintptr(unsafe.Pointer(titlePtr)), 0x00000040)
}

// releaseSingleInstance 釋放鎖（正常結束時）。
func releaseSingleInstance() {
	if singleInstanceMutex != 0 {
		_ = syscall.CloseHandle(singleInstanceMutex)
		singleInstanceMutex = 0
	}
}
