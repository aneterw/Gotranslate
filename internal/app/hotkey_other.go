//go:build !windows

// Package app — 非 Windows 平台的快捷鍵 no-op（保持跨平台可編譯）。
package app

import "log"

// HotkeyState 是熱鍵執行緒句柄（非 Windows 平台僅佔位，供跨平台呼叫）。
type HotkeyState struct {
	stopped bool
}

// hotkeyCmd 是送給熱鍵執行緒的命令（非 Windows 平台未用，僅佔位）。
type hotkeyCmd struct {
	action string
	specs  map[uint32]string
}

// StartHotkeys 在非 Windows 平台無效。
func StartHotkeys(specs map[uint32]string, onHotkey func(id uint32)) *HotkeyState {
	log.Printf("[hotkey] 非 Windows 平台，跳過")
	return &HotkeyState{stopped: true}
}

// UpdateHotkeys 在非 Windows 平台無效。
func (s *HotkeyState) UpdateHotkeys(specs map[uint32]string) {
	if s == nil {
		return
	}
}

// StopHotkeys 在非 Windows 平台無效。
func (s *HotkeyState) StopHotkeys() {
	if s == nil || s.stopped {
		return
	}
	s.stopped = true
}
