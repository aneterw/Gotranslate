//go:build windows

// Package app — 開機自動啟動（HKCU Run 鍵）。
// 寫 %CurrentUser 的註冊表 Run 值（免提權）：
//
//	HKCU\Software\Microsoft\Windows\CurrentVersion\Run  "GoTranslate" = "<exe>" [-starttray]
//
// 選「隱藏到托盤」時附 -starttray 參，main.go 偵測到就啟動後隱藏主視窗。
package app

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

const (
	autoStartKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	autoStartValue   = "GoTranslate"
	autoStartTrayArg = "-starttray"
)

// currentExePath 回傳本 exe 的絕對路徑。
func currentExePath() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("取執行檔路徑: %v", err)
	}
	return filepath.Abs(p)
}

// AutoStartCommand 組 Run 鍵的指令字串（引號包路徑；tray 模式加參）。
func AutoStartCommand(trayMode bool) (string, error) {
	exe, err := currentExePath()
	if err != nil {
		return "", err
	}
	cmd := `"` + exe + `"`
	if trayMode {
		cmd += " " + autoStartTrayArg
	}
	return cmd, nil
}

// SetAutoStart 開/關開機自動啟動（HKCU Run，免提權）。
func SetAutoStart(enabled bool, trayMode bool) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, autoStartKeyPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("開 Run 鍵失敗: %v", err)
	}
	defer k.Close()
	if enabled {
		cmd, err := AutoStartCommand(trayMode)
		if err != nil {
			return err
		}
		if err := k.SetStringValue(autoStartValue, cmd); err != nil {
			return fmt.Errorf("寫 Run 值失敗: %v", err)
		}
		return nil
	}
	// 刪除（不存在時無視）
	if err := k.DeleteValue(autoStartValue); err != nil && err != registry.ErrNotExist {
		return fmt.Errorf("刪 Run 值失敗: %v", err)
	}
	return nil
}

// AutoStartEnabled 回傳 Run 鍵是否已有 GoTranslate 值。
func AutoStartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, autoStartKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue(autoStartValue)
	return err == nil
}

// IsStartTrayArg 偵測本啟動是否帶 -starttray 參（main.go 用）。
func IsStartTrayArg(args []string) bool {
	for _, a := range args {
		if a == autoStartTrayArg {
			return true
		}
	}
	return false
}
