//go:build !windows

// Package app — 非 Windows 平台的開機啟動 no-op（保持跨平台可編譯）。
package app

import "log"

// SetAutoStart 在非 Windows 平台無效。
func SetAutoStart(enabled, trayMode bool) error {
	log.Printf("[autostart] 非 Windows 平台，跳過")
	return nil
}

// AutoStartEnabled 在非 Windows 平台恆為 false。
func AutoStartEnabled() bool { return false }

// IsStartTrayArg 在非 Windows 平台恆為 false。
func IsStartTrayArg(args []string) bool { return false }
