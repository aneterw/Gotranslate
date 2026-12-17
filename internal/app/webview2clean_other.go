//go:build !windows

// Package app — 非 Windows 平台的 WebView2 清理 no-op（保持跨平台可編譯）。
package app

import "log"

// KillWebView2Descendants 在非 Windows 平台無效。
func KillWebView2Descendants(rootPID uint32) {
	log.Printf("[webview2] 非 Windows 平台，跳過退出清理")
}

// KillOrphanWebView2 在非 Windows 平台無效。
func KillOrphanWebView2() {
	log.Printf("[webview2] 非 Windows 平台，跳過孤兒清理")
}
