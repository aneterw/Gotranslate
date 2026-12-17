// Package app — 系統托盤圖示（energye/systray，維護版純 Go fork，
// Windows 走 x/sys/windows 非 cgo，免 C 工具鏈）。
// 托盤左鍵 → 顯示主視窗；右鍵選單：開啟／結束。
// 2026-12-17：手寫 Win32 message-only 視窗在 Wails+WebView2 環境
// CreateWindowExW 一直回 0（連 PostMessage(NULL) 前綴都不過），改用套件。
package app

import (
	_ "embed"
	"log"

	"gotranslate/internal/config"

	"github.com/energye/systray"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// trayLabels 是托盤選單的多語言文字（依 config.Language）。
type trayLabels struct {
	Open, OpenTip, Shot, ShotTip, Hide, HideTip, Exit, ExitTip string
}

// trayTexts 依 UI 語言回傳托盤選單文字（zh-TW 預設／zh-CN／en／ja）。
func trayTexts() trayLabels {
	lang := "zh-TW"
	if cfg, err := config.Load(); err == nil && cfg.Language != "" {
		lang = cfg.Language
	}
	switch lang {
	case "zh-CN":
		return trayLabels{"打开", "显示主界面", "截图 OCR 翻译", "内建截图选区 → OCR → 填入输入框", "隐藏", "隐藏主界面（保留托盘）", "退出", "退出程序"}
	case "en":
		return trayLabels{"Open", "Show main window", "Screenshot OCR", "Built-in screenshot → OCR → fill input", "Hide", "Hide main window (keep tray)", "Quit", "Quit program"}
	case "ja":
		return trayLabels{"開く", "メイン画面を表示", "スクショ OCR 翻訳", "内蔵スクショ選区 → OCR → 入力欄に記入", "隠す", "メイン画面を隠す（トレイ保持）", "終了", "プログラムを終了"}
	default:
		return trayLabels{"開啟", "顯示主視窗", "截圖 OCR 翻譯", "內建截圖選區 → OCR → 填入輸入框", "隱藏", "隱藏主視窗（保留托盤）", "退出", "退出程式"}
	}
}

//go:embed menuicons/open.ico
var menuIconOpen []byte

//go:embed menuicons/screenshot.ico
var menuIconScreenshot []byte

//go:embed menuicons/hide.ico
var menuIconHide []byte

//go:embed menuicons/exit.ico
var menuIconExit []byte

// StartTray 建立托盤圖示（main 於 Wails 啟動前呼叫；iconBytes = 已 embed 的 ico 內容）。
// 左鍵 → 顯示主視窗；右鍵選單：開啟／結束。
func (a *App) StartTray(iconBytes []byte) {
	a.trayIconBytes = iconBytes
	go systray.Run(a.trayOnReady, a.trayOnExit)
}

// StopTray 移除托盤圖示（main 於程式結束前 defer 呼叫）。
func (a *App) StopTray() {
	systray.Quit()
}

// trayOnReady 是 systray 就緒回調：設圖示、掛左鍵、建選單（依 UI 語言）。
func (a *App) trayOnReady() {
	systray.SetIcon(a.trayIconBytes)
	systray.SetOnClick(func(_ systray.IMenu) {
		a.trayShowMain()
	})
	t := trayTexts()
	mOpen := systray.AddMenuItem(t.Open, t.OpenTip)
	mOpen.Click(func() {
		a.trayShowMain()
	})
	mOpen.SetIcon(menuIconOpen)

	mShot := systray.AddMenuItem(t.Shot, t.ShotTip)
	mShot.Click(func() {
		a.trayScreenshot()
	})
	mShot.SetIcon(menuIconScreenshot)

	mHide := systray.AddMenuItem(t.Hide, t.HideTip)
	mHide.Click(func() {
		if a.ctx != nil {
			runtime.WindowHide(a.ctx)
			log.Printf("[tray] 選單 → 隱藏視窗")
		}
	})
	mHide.SetIcon(menuIconHide)

	systray.AddSeparator()

	mExit := systray.AddMenuItem(t.Exit, t.ExitTip)
	mExit.Click(func() {
		log.Printf("[tray] 選單 → 退出")
		if a.ctx != nil {
			// forceQuit：放行 OnBeforeClose（否則 runtime.Quit 重觸發時被關閉攔截擋住，退出不了）
			a.forceQuit = true
			runtime.Quit(a.ctx)
		}
	})
	mExit.SetIcon(menuIconExit)
}

// trayScreenshot：托盤「截圖 OCR 翻譯」→ 跑內建截圖選區（BeginScreenShot 隱藏-放大-
// 抓全螢幕），完成後以 Wails event 把 ScreenshotInfo 推給前端掛選區 UI。
func (a *App) trayScreenshot() {
	if a.ctx == nil {
		return
	}
	shot, err := a.BeginScreenShot()
	if err != nil {
		log.Printf("[tray] 截圖失敗: %v", err)
		return
	}
	log.Printf("[tray] 選單 → 截圖 OCR 翻譯，前端掛選區")
	runtime.EventsEmit(a.ctx, "gt:tray-screenshot", shot)
}

// trayOnExit 是 systray 結束回調。
func (a *App) trayOnExit() {
	log.Printf("[tray] systray 已結束")
}

// trayShowMain：托盤左鍵 → 顯示主視窗。
// 走 Win32 SW_RESTORE（最小化/隱藏都能救回；HWND 找不到落回 Wails）。
func (a *App) trayShowMain() {
	if a.ctx == nil {
		return
	}
	if !showMainWin32() {
		runtime.WindowShow(a.ctx)
	}
	log.Printf("[tray] 左鍵 → 顯示主視窗")
}
