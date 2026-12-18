// GoTranslate — 文字翻譯 + 朗讀工具
// 後端：Wails v2 + Go（translate / llm / tts / history）
// 前端：frontend/（HTML/CSS/JS 單頁 UI）
package main

import (
	"embed"
	"io"
	"log"
	"os"
	"path/filepath"

	"gotranslate/internal/app"
	"gotranslate/internal/config"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

//go:embed frontend/index.html
//go:embed frontend/app.js
//go:embed frontend/i18n.js
//go:embed frontend/style.css
var frontend embed.FS

// 視窗圖示：icon.rc 以資源 ID 3（Wails 的 winc.AppIconID）內嵌 icon.ico，
// 經 windres 編成 rsrc.syso，連結進 exe 後檔案總管與標題列都會顯示圖示。
// 重建指令：windres -i icon.rc -o rsrc.syso -O coff -F pe-x86-64
//
//go:embed icon/icon.ico
var iconData []byte

// buildID 寫入 go.log 的啟動版本戳記。建置時可用
//
//	-ldflags "-X main.buildID=20261216"
//
// 蓋成日期戳記；沒蓋就顯示 "dev"。
var buildID = "dev"

func main() {
	// log 初始化放最前：被單例鎖擋掉的重複啟動也要在 go.log 留痕跡，
	// 否則「新啟動被擋、無 log、以為舊例在跑」會長期誤診（2026-12-18 事故）。
	if f, err := os.OpenFile(filepath.Join(config.ConfigPath(), "..", "go.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
		log.SetOutput(io.MultiWriter(os.Stderr, f))
		defer f.Close()
	}

	// 單實例：兩支 GoTranslate 同時存在會共寫同一個 WebView2 使用者資料目錄，
	// 後開的那支頁面載入不了（按鈕全沒反應）並互相覆蓋 config.json。
	// 重複啟動時彈提示並直接退出。
	if !acquireSingleInstance() {
		log.Printf("[single] 被單例鎖擋下：GoTranslate 已在執行，此例退出")
		return
	}
	defer releaseSingleInstance()

	// 版本戳記：每次啟動印出 build id，出問題時一眼看出跑的是哪一版，
	// 避免「改了源码卻在跑舊 exe」的長期誤診。
	log.Printf("[build] start id=%q exe=%s", buildID, os.Args[0])

	a := app.NewApp()
	a.SetBuildID(buildID) // 設定頁最下方「版本」顯示（跟 go.log 戳記同值）

	// WebView2 殘留清理：啟動時清舊 session 孤兒（父 PID 已死的 msedgewebview2）
	app.KillOrphanWebView2()

	// 系統托盤：執行中顯示托盤圖示，左鍵 → 顯示主視窗；程式結束前移除。
	a.StartTray(iconData)
	defer a.StopTray()

	err := wails.Run(&options.App{
		Title:         "GoTranslate",
		Width:         400,
		Height:        560,
		MinWidth:      400,
		MinHeight:     260,
		Assets:        frontend,
		OnStartup:     a.Startup,
		OnShutdown:    a.Shutdown,
		OnBeforeClose: a.OnBeforeClose,
		Bind:          []interface{}{a},
		Windows: &windows.Options{
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	// WebView2 子進程樹（browser/renderer/GPU）不自動退：退前殺本程序的
	// msedgewebview2 後代，防殘留。
	app.KillWebView2Descendants(uint32(os.Getpid()))
}
