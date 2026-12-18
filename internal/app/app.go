// Package app 是 Wails 後端 service：把 translate / llm / tts / history
// 包成前端可直接呼叫的方法。
package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"gotranslate/internal/config"
	"gotranslate/internal/history"
	"gotranslate/internal/llm"
	"gotranslate/internal/translate"
	"gotranslate/internal/tts"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// App 是註冊到 Wails 的後端 service。
type App struct {
	ctx context.Context
	// 內建截圖：BeginScreenShot 前記住的視窗狀態，EndScreenShot 時還原
	savedX, savedY, savedW, savedH int
	savedStatePhys                 bool   // 截圖前狀態是否 Win32 物理像素（EndScreenShot 走哪條還原路）
	lastShot                       string // 最近一次截圖（base64 PNG），供前端選區後裁剪
	trayIconBytes                  []byte // embed 的 ico 內容，托盤圖示用（tray.go）
	buildID                        string // main.go 注入（ldflags -X main.buildID），GetVersion 顯示用
	// 全域快捷鍵（hotkey.go）：id 1=主畫面、id 2=截圖 OCR
	hotkeys    *HotkeyState
	hotkeyMain string
	hotkeyShot string
	// 關閉確認（OnBeforeClose）：forceQuit＝程式路徑（托盤「退出」等）直接關，
	// 不彈提示；closePending＝前端三選一對話顯示中，擋重入 X
	forceQuit    bool
	closePending bool
}

// NewApp 建立 App。
func NewApp() *App {
	return &App{}
}

// ApplyWindowIcon 把 embed 的 ico 執行期灌成視窗圖示（標題列＋工作列）。
// Wails 建視窗時從 embed 資源 set icon 這條路在某些環境失效（工作列無圖示，
// 2026-12-17），改執行期 WM_SETICON 直接灌，穩。
func (a *App) ApplyWindowIcon() {
	if len(a.trayIconBytes) == 0 {
		return
	}
	setWindowIconFromBytes(a.trayIconBytes)
}

// Startup 在 Wails 啟動時呼叫。
func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx
	// 視窗圖示：執行期 WM_SETICON 灌 embed ico（標題列＋工作列）
	a.ApplyWindowIcon()
	// 依設定的 history_limit 同步執行期歷史上限（預設 200），
	// 讓「歷史」頁真正保留設定筆數，而非被後端硬編 200 淘汰。
	if cfg, err := config.Load(); err == nil {
		n := cfg.HistoryLimit
		if n <= 0 {
			n = 200
		}
		history.SetLimit(n)
		// 全域快捷鍵：主畫面（預設 Alt+=）＋截圖 OCR（預設 Alt+-）
		a.hotkeyMain = cfg.HotkeyMain
		a.hotkeyShot = cfg.HotkeyShot
	}
	if a.hotkeys == nil {
		a.RefreshHotkeys(a.hotkeyMain, a.hotkeyShot)
	}
	// 開機自動載入「隱藏到托盤」模式（-starttray）：稍候視窗建立後隱藏，
	// 留托盤圖示待命。延遲確保 Wails 已建視窗再隱藏，免 hide 落空。
	if IsStartTrayArg(os.Args[1:]) {
		go func() {
			time.Sleep(800 * time.Millisecond)
			if a.ctx != nil {
				runtime.WindowHide(a.ctx)
				log.Printf("[startup] -starttray → 隱藏到托盤")
			}
		}()
	}
}

// Shutdown 在 Wails 關閉時呼叫。
func (a *App) Shutdown(ctx context.Context) {
	if a.hotkeys != nil {
		a.hotkeys.StopHotkeys()
	}
}

// =====================================================================
// 全域快捷鍵與開機自動啟動
// =====================================================================

const (
	hotkeyIDMain = 1 // 主畫面快捷鍵
	hotkeyIDShot = 2 // 截圖 OCR 快捷鍵
)

// RefreshHotkeys 以新快捷鍵字串重註冊全域熱鍵（改鍵走熱鍵執行緒自身，免跨執行緒殘留）。
// 啟動（Startup）與設定變更（SaveConfig）各跑一次。
func (a *App) RefreshHotkeys(mainSpec, shotSpec string) {
	a.hotkeyMain = mainSpec
	a.hotkeyShot = shotSpec
	specs := map[uint32]string{hotkeyIDMain: mainSpec, hotkeyIDShot: shotSpec}
	if a.hotkeys == nil {
		a.hotkeys = StartHotkeys(specs, a.onHotkey)
		return
	}
	// 既有執行緒上重註冊（先解全部舊的再套新的）
	a.hotkeys.UpdateHotkeys(specs)
}

// onHotkey 在熱鍵執行緒上派發：1=顯示主畫面、2=截圖 OCR（走托盤同一路徑）。
func (a *App) onHotkey(id uint32) {
	if a.ctx == nil {
		return
	}
	switch id {
	case hotkeyIDMain:
		if !showMainWin32() {
			runtime.WindowShow(a.ctx)
		}
		log.Printf("[hotkey] 主畫面快捷鍵 → 顯示主視窗")
	case hotkeyIDShot:
		log.Printf("[hotkey] 截圖快捷鍵 → 截圖 OCR")
		a.trayScreenshot()
	}
}

// SetAutoStart 開/關開機自動啟動（HKCU Run，免提權）。
// trayMode=true 時 Run 值附 -starttray 參（啟動後隱藏到托盤）。
func (a *App) SetAutoStart(enabled, trayMode bool) error {
	if err := SetAutoStart(enabled, trayMode); err != nil {
		return err
	}
	log.Printf("[autostart] 開機自動啟動 %v（tray 模式=%v）", enabled, trayMode)
	return nil
}

// GetAutoStart 回傳 Run 鍵是否已註冊本 APP。
func (a *App) GetAutoStart() bool {
	return AutoStartEnabled()
}

// SetBuildID 由 main.go 注入 buildID（main 包 ldflags 變數），GetVersion 顯示用。
func (a *App) SetBuildID(id string) {
	a.buildID = id
}

// GetVersion 回傳「版本名稱」：AppVersion（跟 ISCC 同步）＋ buildID（go.log 戳記）。
// 前端設定頁最下方顯示；dev build 時 buildID 留空就只顯示 AppVersion。
func (a *App) GetVersion() string {
	if a.buildID == "" || a.buildID == "dev" {
		return AppVersion
	}
	return AppVersion + "（" + a.buildID + "）"
}

// =====================================================================
// 關閉視窗三選一（Wails OnBeforeClose 鉤子，main.go options 掛上）
// =====================================================================

// OnBeforeClose 攔下視窗 X 關閉，回 true 阻止。
// 邏輯：
//   - forceQuit（已選「完全離開」或程式路徑如托盤退出）→ false 放行
//   - config.CloseBehavior != "ask"（記住過）→ 直接執行對應動作並回 true 阻止 X 預設關閉
//   - "ask"（預設）→ 發 event gt:close-confirm 給前端彈三選一對話，回 true 等答覆
func (a *App) OnBeforeClose(ctx context.Context) bool {
	if a.forceQuit {
		return false // 已決定的真正離開：放行
	}
	if a.ctx == nil {
		return false
	}
	cfg, err := config.Load()
	if err == nil && cfg.CloseBehavior != "ask" && cfg.CloseBehavior != "" {
		if cfg.CloseBehavior == "exit" {
			// 記住「完全離開」：X 直接放行真正關閉（別回 true，否则關不掉）
			log.Printf("[close] 記住動作＝exit，直接離開")
			return false
		}
		a.doCloseAction(cfg.CloseBehavior)
		return true // 隱藏/最小化：動作已執行，阻止 X 預設關閉路徑
	}
	if a.closePending {
		return true // 對話已顯示中，擋重入 X
	}
	a.closePending = true
	log.Printf("[close] 彈三選一對話（完全離開/隱藏到系統匣/最小化）")
	runtime.EventsEmit(a.ctx, "gt:close-confirm")
	return true
}

// doCloseAction 依動作執行：exit＝全關；tray＝隱藏到托盤；minimize＝縮到工作列。
func (a *App) doCloseAction(action string) {
	switch action {
	case "tray":
		runtime.WindowHide(a.ctx)
		log.Printf("[close] 隱藏到系統匣")
	case "minimize":
		runtime.WindowMinimise(a.ctx)
		log.Printf("[close] 最小化到工作列")
	default: // exit
		a.forceQuit = true // 放行真正關閉
		log.Printf("[close] 完全離開")
	}
}

// CloseDecision 是前端三選一對話的答覆（Wails binding）。
// action：exit/tray/minimize；remember=true 時存「直接做此動作、不再提示」。
func (a *App) CloseDecision(action string, remember bool) {
	a.closePending = false
	if remember {
		cfg, err := config.Load()
		if err == nil {
			cfg.CloseBehavior = action
			if sErr := cfg.Save(); sErr != nil {
				log.Printf("[close] 存記住設定失敗: %v", sErr)
			} else {
				log.Printf("[close] 已記住：%s（不再提示）", action)
			}
		}
	}
	a.doCloseAction(action)
	if action == "exit" {
		// forceQuit 已設 → OnBeforeClose 放行；主動 Quit 觸發關閉流程
		runtime.Quit(a.ctx)
	}
}

// CloseCancel 是前端對話「取消」：只收對話框、視窗照開（解擋重入旗標）。
func (a *App) CloseCancel() {
	a.closePending = false
	log.Printf("[close] 對話取消，視窗照開")
}

// =====================================================================
// 視窗控制
// =====================================================================

// SetAlwaysOnTop 切換置頂。Wails runtime.WindowSetAlwaysOnTop 在 Windows
// 端會呼叫 Win32 SetWindowPos(HWND_TOPMOST)（winc/controlbase.go），本身可用；
// 置頂「沒交付」的真正原因是啟動時未套用存檔的 always_on_top（已在前端
// initInner 補上呼叫 SetAlwaysOnTop(true)），2026-12-16。
func (a *App) SetAlwaysOnTop(on bool) {
	runtime.WindowSetAlwaysOnTop(a.ctx, on)
	log.Printf("[window] SetAlwaysOnTop(%v)", on)
}

// SetPosition 設定視窗位置。
func (a *App) SetPosition(x, y int) {
	runtime.WindowSetPosition(a.ctx, x, y)
}

// ScreenshotInfo 是 BeginScreenShot 回給前端的截圖資訊。
type ScreenshotInfo struct {
	Base64 string `json:"base64"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// BeginScreenShot 內建截圖：還原（解除最小化）→ 隱藏視窗 → GDI 抓整屏 →
// 視窗放大到工作區顯示截圖（前端在視窗上畫拖框選區）。截圖不包含本 APP 自身。
// 最小化/隱藏中也可靠：位置走 Win32 GetWindowPlacement（最小化也回正常位置），
// 放大走 Win32 SetWindowPos（隱藏中即時生效，免 Wails resize 迴圈全失敗）。
// 一進門就設 lastShot="pending"：看門狗可能已帶著 in-flight 的 fit 進入 Go，
// 放大視窗後它才落地 WindowSetSize(400,h) → 全屏選區被縮回小方塊。
func (a *App) BeginScreenShot() (ScreenshotInfo, error) {
	a.lastShot = "pending"
	// 最小化中先還原（SW_RESTORE）再量測：最小化視窗量測全 0，
	// 還原後 GetWindowRect 才回真實位置大小。
	if isMinimised() {
		restoreFromMinimise()
	}
	// 記原狀態：Win32 量測（物理像素）；取不到落回 Wails，再 0 值落回預設 400x560。
	a.savedStatePhys = false
	if x, y, w, h, ok := normalWindowRect(); ok {
		a.savedX, a.savedY, a.savedW, a.savedH = x, y, w, h
		a.savedStatePhys = true
	} else {
		a.savedX, a.savedY = runtime.WindowGetPosition(a.ctx)
		a.savedW, a.savedH = runtime.WindowGetSize(a.ctx)
	}
	if a.savedW <= 0 || a.savedH <= 0 {
		a.savedW, a.savedH = 400, 560 // 預設視窗尺寸兜底（EndScreenShot 還原用）
	}
	runtime.WindowHide(a.ctx)
	time.Sleep(250 * time.Millisecond) // 等隱藏完成，視窗才不在截圖裡
	// 截「虛擬桌面全幅」（所有顯示器並集）：5120x1440 單超寬屏＝整屏，
	// 多螢幕也全含。左上角 (vx,vy) 可能負（副屏在主屏左側）。
	b64, w, h, vx, vy, err := captureVirtualScreenPNG()
	if err != nil {
		a.lastShot = ""
		a.showMainWindow()
		return ScreenshotInfo{}, fmt.Errorf("截圖失敗: %v", err)
	}
	a.lastShot = b64
	// 選區視窗＝整個虛擬桌面（全螢幕選區，1:1 無 letterbox 黑邊）。
	setMainWindowSizePhysical(vx, vy, w, h)
	aw, ah := a.mainWindowSize()
	log.Printf("[screenshot] window %dx%d -> %dx%d at %d,%d (virtual %dx%d at %d,%d)", a.savedW, a.savedH, aw, ah, vx, vy, w, h, vx, vy)
	// 放大後保持隱藏：前端把選區 UI（黑底＋提示＋截圖）掛好後呼叫 RevealScreenShot
	// 才顯示視窗 — 避免「全屏空白閃一下、才出現截圖」的中段閃爍。
	return ScreenshotInfo{Base64: b64, Width: w, Height: h}, nil
}

// showMainWindow 顯示主視窗（Win32 SW_SHOWNORMAL 隱藏中也可靠；HWND 取不到落回 Wails）。
func (a *App) showMainWindow() {
	if !showMainWin32() {
		runtime.WindowShow(a.ctx)
	}
}

// mainWindowSize 回傳主視窗目前大小（Win32 物理像素優先，取不到落回 Wails）。
func (a *App) mainWindowSize() (int, int) {
	_, _, w, h, ok := normalWindowRect()
	if ok {
		return w, h
	}
	return runtime.WindowGetSize(a.ctx)
}

// RevealScreenShot 前端選區 UI 就緒後顯示視窗（截圖全屏畫面一次到位、無閃爍）。
// 非截圖中（lastShot 空）無效。
func (a *App) RevealScreenShot() {
	if a.lastShot == "" {
		return
	}
	a.showMainWindow()
}

// EndScreenShot 結束選區：視窗縮回正常尺寸、**置中於整個虛擬桌面（偏上 1/3 處）**
// （前端選完區或按 Esc 後呼叫）。
func (a *App) EndScreenShot() {
	if a.lastShot == "" {
		return
	}
	// 正常尺寸：截圖前記的原大小；取不到用預設 400x560
	aw, ah := a.savedW, a.savedH
	if aw <= 0 || ah <= 0 {
		aw, ah = 400, 560
	}
	// 置中於虛擬桌面（涵蓋所有螢幕），垂直偏上 1/3——「螢幕正中間」
	vx, vy, vw, vh := VirtualScreenBounds()
	cx := vx + (vw-aw)/2
	cy := vy + vh/4
	if a.savedStatePhys && a.savedW > 0 && a.savedH > 0 {
		setMainWindowSizePhysical(cx, cy, aw, ah)
	} else {
		runtime.WindowSetSize(a.ctx, aw, ah)
		runtime.WindowSetPosition(a.ctx, cx, cy)
	}
	a.showMainWindow() // 保險：若尚未 Reveal 也確保還原後可見
	a.lastShot = ""
	log.Printf("[screenshot] 選區結束 → 視窗 %dx%d 置中 %d,%d（virtual %dx%d）", aw, ah, cx, cy, vw, vh)
}

// FitWindowHeight 依前端量到的內容高度調整視窗高度。
// contentHeight 是 WebView 客戶區所需高度；innerHeight 是目前客戶區高度；
// availHeight 是「螢幕可用區域」高度（JS 端 screen.availHeight，CSS 邏輯像素、
// 已扣工作列）——由前端傳入，比 Win32 取顯示器可靠。
// 視窗高度會卡住 availHeight：內容（含上方固定列）超過時視窗不再長高，
// 回傳 clamped=true 給前端，讓它把「服務列」改內部滾動（工具列/輸入/語言列固定）。
func (a *App) FitWindowHeight(contentHeight, innerHeight, availHeight int) bool {
	// 截圖進行中（lastShot 非空）絕不調整視窗：視窗此時放大到全螢幕顯示截圖選區，
	// 看門狗若鑽進來把視窗縮回內容高度，選區就縮成一小塊（要手點「放大到全螢幕」）。
	if a.lastShot != "" {
		return false
	}
	_, outerHeight := runtime.WindowGetSize(a.ctx)
	chrome := outerHeight - innerHeight
	if chrome <= 0 || chrome > 200 {
		chrome = 40 // 備援：一般 Windows 標題列約 31~40px
	}
	// chrome 由目前視窗外框 − WebView 客戶區反推，精確補償標題列／邊框。
	// 不再加餘量：過去 +12px 使 steady state 客戶區永遠比內容高 12px，
	// 看門狗每 400ms 都判定「不合」→ 無限 WindowSetSize → 底邊白線閃爍。
	h := contentHeight + chrome
	if h < 260 {
		h = 260
	}
	// 卡住螢幕可用區域（JS 傳入；取不到時回退 Win32 路徑），避免視窗超出螢幕。
	// 再收小 50px 緩衝：視窗不貼滿可用區（wa=1100 → 目標 1050），
	// 服務列區留出明確的內部滾動範圍。
	maxH := availHeight
	if maxH <= 0 {
		maxH = workAreaLogicalHeight()
	}
	if maxH > 50 {
		maxH -= 50
	}
	clamped := maxH > 0 && h > maxH
	if clamped {
		h = maxH
	}
	a.logFitState(contentHeight, innerHeight, maxH, h, clamped, outerHeight)
	// 已是目標高度（±2px）就不動視窗，避免 min-height 鉗制等情境重複 SetSize
	if outerHeight == h || outerHeight == h+1 || outerHeight == h-1 {
		return clamped
	}
	runtime.WindowSetSize(a.ctx, 400, h)
	return clamped
}

// fitLogSig / fitLogOuter：[fit] 日誌節流狀態（參數組合變化才印，
// 避免看門狗每 400ms 轟炸 go.log）。
var (
	fitLogSig   int
	fitLogOuter int
)

// logFitState 印 [fit] 除錯行：wa=0 即「可用區域」取不到（不卡屏、不捲動）。
func (a *App) logFitState(content, inner, wa, h int, clamped bool, outer int) {
	sig := content*100000000 + wa*100000 + h*1000 + inner
	if sig == fitLogSig && outer == fitLogOuter {
		return
	}
	fitLogSig = sig
	fitLogOuter = outer
	log.Printf("[fit] content=%d inner=%d wa=%d target=%d clamped=%v outer=%d", content, inner, wa, h, clamped, outer)
}

// =====================================================================
// 剪貼板監聽（timer 輪詢）
// =====================================================================

var clipboardTimer *time.Ticker
var lastClipboard string

// StartClipboardWatch 啟動剪貼板監聽：每 2 秒讀剪貼板，變化時把文字送進前端
// （Wails event "gt:clipboard"，前端監聽後填入來源框並自動翻譯）。
func (a *App) StartClipboardWatch(enabled bool) {
	if enabled {
		if clipboardTimer == nil {
			clipboardTimer = time.NewTicker(2 * time.Second)
			go func() {
				for range clipboardTimer.C {
					text, err := a.GetClipboardText()
					if err != nil {
						continue
					}
					if text != "" && text != lastClipboard {
						lastClipboard = text
						runtime.EventsEmit(a.ctx, "gt:clipboard", text)
					}
				}
			}()
		}
	} else {
		if clipboardTimer != nil {
			clipboardTimer.Stop()
			clipboardTimer = nil
		}
	}
}

// =====================================================================
// 翻譯
// =====================================================================

// ServiceInfo 描述一個翻譯服務的狀態（UI 顯示用）。
type ServiceInfo struct {
	Name    string   `json:"name"`
	Icon    string   `json:"icon"`
	Enabled bool     `json:"enabled"`
	IsBuilt bool     `json:"is_built"` // 內建（免 key）
	Models  []string `json:"models,omitempty"`
}

// Service 是一次翻譯結果。
type Service struct {
	Name         string `json:"name"`
	Text         string `json:"text"`
	ElapsedMs    int64  `json:"elapsed_ms"`
	OK           bool   `json:"ok"`
	Error        string `json:"error,omitempty"`
	DetectedLang string `json:"detected_lang,omitempty"`
}

// Translate 用指定服務翻譯。service 為 "auto" 時走 Google + 彩雲並行。
// 若 service 為 ""，則回傳目前「勾選顯示」的全部服務結果（多引擎並排）。
// recordHistory=false 供「偵測語言」等輔助呼叫使用：只翻譯、不寫入歷史
// （否則偵測固定走 Google，會在歷史塞滿使用者沒要求過的 Google 筆）。
func (a *App) Translate(text, sourceLang, targetLang, service string, recordHistory bool) ([]Service, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, fmt.Errorf("沒有可翻譯的文字")
	}
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}

	if sourceLang == "" || sourceLang == "auto" {
		sourceLang = translate.Detect(text)
	}

	var services []Service

	switch service {
	case "auto", "":
		// 自動：依「設定頁勾選顯示」的服務並行翻譯，全部顯示並排。
		// 勾選 google/caiyun 才跑（免 key）；微軟/DeepL/Ollama/AI 有 key/設定才跑。
		for _, name := range a.EnabledServices() {
			switch name {
			case "google":
				services = append(services, a.translateGoogle(text, sourceLang, targetLang))
			case "caiyun":
				services = append(services, a.translateCaiyun(text, sourceLang, targetLang))
			case "kingsoft":
				services = append(services, a.translateKingsoft(text, sourceLang, targetLang))
			case "msedge":
				services = append(services, a.translateMsEdge(text, sourceLang, targetLang))
			case "yandex":
				services = append(services, a.translateYandex(text, sourceLang, targetLang))
			case "microsoft":
				svc := cfg.Services["microsoft"]
				services = append(services, a.translateMicrosoft(text, sourceLang, targetLang, translate.MicrosoftConfig{
					Key: svc.Key, Endpoint: svc.Endpoint, Region: svc.Region,
				}))
			case "deepl":
				svc := cfg.Services["deepl"]
				services = append(services, a.translateDeepL(text, sourceLang, targetLang, translate.DeepLConfig{
					Key: svc.Key, Endpoint: svc.Endpoint,
				}))
			case "ollama":
				services = append(services, a.translateOllama(text, sourceLang, targetLang, cfg.Ollama))
			case "ai":
				services = append(services, a.translateAI(text, sourceLang, targetLang, cfg.LLM))
			}
		}
		// 一個都沒勾選時不偷打免 key 引擎：未許可的服務一律不發請求。
	case "google":
		services = append(services, a.translateGoogle(text, sourceLang, targetLang))
	case "caiyun":
		services = append(services, a.translateCaiyun(text, sourceLang, targetLang))
	case "microsoft":
		svc := cfg.Services["microsoft"]
		services = append(services, a.translateMicrosoft(text, sourceLang, targetLang, translate.MicrosoftConfig{
			Key: svc.Key, Endpoint: svc.Endpoint, Region: svc.Region,
		}))
	case "deepl":
		svc := cfg.Services["deepl"]
		services = append(services, a.translateDeepL(text, sourceLang, targetLang, translate.DeepLConfig{
			Key: svc.Key, Endpoint: svc.Endpoint,
		}))
	case "kingsoft":
		services = append(services, a.translateKingsoft(text, sourceLang, targetLang))
	case "msedge":
		services = append(services, a.translateMsEdge(text, sourceLang, targetLang))
	case "yandex":
		services = append(services, a.translateYandex(text, sourceLang, targetLang))
	case "ollama":
		services = append(services, a.translateOllama(text, sourceLang, targetLang, cfg.Ollama))
	case "ai":
		services = append(services, a.translateAI(text, sourceLang, targetLang, cfg.LLM))
	default:
		return nil, fmt.Errorf("未知服務: %s", service)
	}

	// 繁中目標：簡繁轉換
	if translate.IsTraditional(targetLang) {
		for i := range services {
			if services[i].OK {
				services[i].Text = translate.SimplifiedToTraditional(services[i].Text)
			}
		}
	}

	// 歷史（只記錄 auto / 單一服務的成功結果）；recordHistory=false（偵測語言等）不記
	if recordHistory {
		for _, s := range services {
			if s.OK {
				history.Add(text, s.Text, sourceLang, targetLang, s.Name)
				break
			}
		}
	}
	return services, nil
}

// DetectLang 本地粗判來源語言（假名→ja、漢字→繁/簡、西文→en），
// 純離線、不發任何 API 請求。供「偵測語言」按鈕用，取代過去借道 Google 的做法。
// 回傳 "" 表示無法判定（交給服務端 auto）。
func (a *App) DetectLang(text string) string {
	return translate.Detect(strings.TrimSpace(text))
}

func (a *App) translateGoogle(text, from, to string) Service {
	start := time.Now()
	// 用 context timeout 包一層
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	out, detectedLang, err := translate.GoogleTranslate(ctx, from, to, text)
	svc := Service{Name: "Google", ElapsedMs: time.Since(start).Milliseconds(), DetectedLang: detectedLang}
	if err != nil {
		svc.Error = err.Error()
		return svc
	}
	svc.Text = out
	svc.OK = true
	return svc
}

func (a *App) translateCaiyun(text, from, to string) Service {
	start := time.Now()
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	out, err := translate.CaiyunTranslate(ctx, from, to, text)
	svc := Service{Name: "彩雲", ElapsedMs: time.Since(start).Milliseconds()}
	if err != nil {
		svc.Error = err.Error()
		return svc
	}
	svc.Text = out
	svc.OK = true
	return svc
}

func (a *App) translateMicrosoft(text, from, to string, cfg translate.MicrosoftConfig) Service {
	start := time.Now()
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	out, err := translate.MicrosoftTranslate(ctx, from, to, text, cfg)
	svc := Service{Name: "微軟", ElapsedMs: time.Since(start).Milliseconds()}
	if err != nil {
		svc.Error = err.Error()
		return svc
	}
	svc.Text = out
	svc.OK = true
	return svc
}

func (a *App) translateDeepL(text, from, to string, cfg translate.DeepLConfig) Service {
	start := time.Now()
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	out, err := translate.DeepLTranslate(ctx, from, to, text, cfg)
	svc := Service{Name: "DeepL", ElapsedMs: time.Since(start).Milliseconds()}
	if err != nil {
		svc.Error = err.Error()
		return svc
	}
	svc.Text = out
	svc.OK = true
	return svc
}

// 金山詞霸（Kingsoft/iciba）免費端點翻譯。
// KingsoftWordCard 金山詞霸單詞卡片：輸入為單個英文單詞時回傳音標／詞性釋義／
// 變位的結構化資料；查無詞條時 Found=false（前端回退一般翻譯）。
func (a *App) KingsoftWordCard(word string) (translate.WordCard, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
	defer cancel()
	return translate.KingsoftWordCard(ctx, word)
}

func (a *App) translateKingsoft(text, from, to string) Service {
	start := time.Now()
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	out, err := translate.KingsoftTranslate(ctx, from, to, text)
	svc := Service{Name: "金山", ElapsedMs: time.Since(start).Milliseconds()}
	if err != nil {
		svc.Error = err.Error()
		return svc
	}
	svc.Text = out
	svc.OK = true
	return svc
}

func (a *App) translateMsEdge(text, from, to string) Service {
	start := time.Now()
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	out, err := translate.MicrosoftEdgeTranslate(ctx, from, to, text)
	svc := Service{Name: "微軟內建", ElapsedMs: time.Since(start).Milliseconds()}
	if err != nil {
		svc.Error = err.Error()
		return svc
	}
	svc.Text = out
	svc.OK = true
	return svc
}

func (a *App) translateYandex(text, from, to string) Service {
	start := time.Now()
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	out, err := translate.YandexTranslate(ctx, from, to, text)
	svc := Service{Name: "Yandex", ElapsedMs: time.Since(start).Milliseconds()}
	if err != nil {
		svc.Error = err.Error()
		return svc
	}
	svc.Text = out
	svc.OK = true
	return svc
}

func (a *App) translateOllama(text, from, to string, cfg config.OllamaConfig) Service {
	start := time.Now()
	ctx, cancel := context.WithTimeout(a.ctx, 300*time.Second)
	defer cancel()
	out, err := llm.OllamaTranslate(ctx, cfg.BaseURL, cfg.Model, from, to, text)
	svc := Service{Name: "Ollama", ElapsedMs: time.Since(start).Milliseconds()}
	if err != nil {
		svc.Error = err.Error()
		return svc
	}
	svc.Text = out
	svc.OK = true
	return svc
}

func (a *App) translateAI(text, from, to string, cfg config.LLMConfig) Service {
	start := time.Now()
	ctx, cancel := context.WithTimeout(a.ctx, 120*time.Second)
	defer cancel()
	temp := cfg.LLMTemperatureValue()
	out, err := llm.Translate(ctx, llm.Config{
		BaseURL: cfg.BaseURL, APIKey: cfg.APIKey, Model: cfg.Model, Temperature: temp,
	}, from, to, text)
	svc := Service{Name: "AI", ElapsedMs: time.Since(start).Milliseconds()}
	if err != nil {
		svc.Error = err.Error()
		return svc
	}
	svc.Text = out
	svc.OK = true
	return svc
}

// ServiceList 回傳「設定頁可勾選顯示」的完整服務清單（含是否內建）。
// 前端把勾選結果存到 Services[name].Enabled，Translate() 只顯示勾選的。
func (a *App) ServiceList() []ServiceInfo {
	cfg, _ := config.Load()
	all := []string{"google", "caiyun", "kingsoft", "msedge", "yandex", "microsoft", "deepl", "ollama", "ai"}
	out := make([]ServiceInfo, 0, len(all))
	for _, n := range all {
		info := ServiceInfo{Name: n, Icon: n, IsBuilt: n == "google" || n == "caiyun" || n == "kingsoft" || n == "msedge" || n == "yandex"}
		info.Enabled = cfg.Services[n].Enabled // 「顯示在介面」的勾選狀態
		out = append(out, info)
	}
	return out
}

// EnabledServices 回傳目前勾選「顯示在介面」的服務清單。
func (a *App) EnabledServices() []string {
	cfg, _ := config.Load()
	out := make([]string, 0, len(cfg.Services))
	for n, s := range cfg.Services {
		if s.Enabled {
			out = append(out, n)
		}
	}
	return out
}

// =====================================================================
// 設定
// =====================================================================

// GetConfig 回傳目前設定。
func (a *App) GetConfig() (*config.Config, error) {
	return config.Load()
}

// SaveConfig 儲存設定。接收前端傳來的 JSON 字串並自行解析，
// 避免 Wails binding 對 struct 參數的序列化差異造成欄位遺失。
func (a *App) SaveConfig(jsonStr string) error {
	if strings.TrimSpace(jsonStr) == "" {
		return fmt.Errorf("設定為空")
	}
	var cfg config.Config
	if err := json.Unmarshal([]byte(jsonStr), &cfg); err != nil {
		return fmt.Errorf("設定解析失敗: %v", err)
	}
	log.Printf("[config] SaveConfig: font=%q, auto_top=%v, clip_watch_n/a, services=%v (all keys: %v), tts=%+v, ollama=%+v, llm.model=%q, history=%d",
		cfg.FontFamily, cfg.AlwaysOnTop, getServiceNames(cfg.Services), allServiceKeys(cfg.Services), cfg.TTS, cfg.Ollama, cfg.LLM.Model, cfg.HistoryLimit)
	// 與磁碟上的既有設定合併：前端送來的 Services 若缺了某個 key（舊版本
	// 前端或呼叫端未同步），保留磁碟上該 key 的既有值；若該 key 在磁碟上
	// 也不存在，採前端送來的值（新增服務）。其餘標量欄位以前端送來為準。
	if old, err := config.Load(); err == nil {
		for k, v := range old.Services {
			if _, ok := cfg.Services[k]; !ok {
				if cfg.Services == nil {
					cfg.Services = map[string]config.ServiceConfig{}
				}
				cfg.Services[k] = v
			}
		}
	}
	if err := cfg.Save(); err != nil {
		return fmt.Errorf("寫 %s 失敗: %v", config.ConfigPath(), err)
	}
	// 快捷鍵／開機自動啟動變更要「即時生效」（存檔同時）：
	a.RefreshHotkeys(cfg.HotkeyMain, cfg.HotkeyShot)
	if err := a.SetAutoStart(cfg.RunAtStartup, cfg.StartupMode == "tray"); err != nil {
		log.Printf("[config] 套用開機自動啟動失敗: %v", err)
	}
	return nil
}

func getServiceNames(m map[string]config.ServiceConfig) []string {
	if m == nil {
		return nil
	}
	var names []string
	for k, v := range m {
		if v.Enabled {
			names = append(names, k)
		}
	}
	return names
}

func allServiceKeys(m map[string]config.ServiceConfig) []string {
	if m == nil {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// isEmptyConfig 判斷是否為「表單未填入」的空設定。
func isEmptyConfig(c *config.Config) bool {
	for _, s := range c.Services {
		if s.Enabled || s.Key != "" || s.Endpoint != "" || s.Region != "" {
			return false
		}
	}
	// 忽略 BaseURL / TTS / HistoryLimit 等系統預設值，只判斷使用者實際設定
	if c.Ollama.Model != "" {
		return false
	}
	if c.LLM.BaseURL != "" || c.LLM.APIKey != "" || c.LLM.Model != "" {
		return false
	}
	return true
}

// ResetConfig 重設為預設。
func (a *App) ResetConfig() error {
	return config.Default().Save()
}

// RestoreConfig 從上一份備份（.bak）還原設定。
func (a *App) RestoreConfig() error {
	return config.RestoreFromBackup()
}

// TestMicrosoft 測試微軟端點。
func (a *App) TestMicrosoft(key, endpoint, region string) error {
	cfg := translate.MicrosoftConfig{Key: key, Endpoint: endpoint, Region: region}
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	_, err := translate.MicrosoftTranslate(ctx, "zh-Hans", "en", "測試", cfg)
	return err
}

// TestDeepL 測試 DeepL 端點。
func (a *App) TestDeepL(key, endpoint string) error {
	cfg := translate.DeepLConfig{Key: key, Endpoint: endpoint}
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	_, err := translate.DeepLTranslate(ctx, "ZH", "EN", "測試", cfg)
	return err
}

// ListAIModels 列出 OpenAI 相容端點的模型清單（供設定頁搜尋並選擇）。
// 直接接收表單上的 Base URL / Key，未儲存也能先搜尋。
func (a *App) ListAIModels(baseURL, apiKey string) ([]string, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
	defer cancel()
	return llm.ListModels(ctx, baseURL, apiKey)
}

// ListOllamaModelsFor 列出指定端點的在地模型（供設定頁搜尋，未儲存也能查）。
func (a *App) ListOllamaModelsFor(baseURL string) ([]string, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	defer cancel()
	if baseURL == "" {
		baseURL = "http://localhost:11434"
	}
	return listOllamaModels(ctx, baseURL)
}

// ListModels 列 Ollama 模型。
func (a *App) ListOllamaModels() ([]string, error) {
	cfg, _ := config.Load()
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	defer cancel()
	base := cfg.Ollama.BaseURL
	if base == "" {
		base = "http://localhost:11434"
	}
	return listOllamaModels(ctx, base)
}

// =====================================================================
// 歷史
// =====================================================================

// GetHistory 回傳翻譯歷史。
func (a *App) GetHistory() []history.Entry {
	return history.Get()
}

// ClearHistory 清空歷史。
func (a *App) ClearHistory() {
	history.Clear()
}

// RemoveHistory 移除單筆。
func (a *App) RemoveHistory(id int) {
	history.Remove(id)
}

// =====================================================================
// 朗讀（TTS）
// =====================================================================

// SapiSpeak 用 SAPI 系統音唸出文字。
func (a *App) SapiSpeak(text, voice, speed string) error {
	log.Printf("[tts] SapiSpeak called: text_len=%d, voice=%q, speed=%q", len(text), voice, speed)
	text = strings.TrimSpace(text)
	if text == "" {
		return fmt.Errorf("沒有可朗讀的文字")
	}
	err := tts.SapiSpeak(text, voice, speed)
	if err != nil {
		log.Printf("[tts] SapiSpeak error: %v", err)
	}
	return err
}

// SapiState 回傳 SAPI 狀態。
func (a *App) SapiState() int {
	v, _ := tts.SapiState()
	return v
}

// SapiStop 停止 SAPI。
func (a *App) SapiStop() error {
	return tts.SapiStop()
}

// SapiVoices 列 SAPI 語音。
func (a *App) SapiVoices() []tts.SapiVoiceInfo {
	return tts.SapiVoices()
}

// SapiVoiceByLang 根據語言代碼（zh/en/ja）選出對應的 SAPI 語音。
func (a *App) SapiVoiceByLang(lang string) (string, error) {
	return tts.SapiVoiceByLang(lang)
}

// SapiHasYunyang 判斷是否有 Yunyang 語音。
func (a *App) SapiHasYunyang() bool {
	return tts.SapiHasYunyang()
}

// EdgeSynthesizeOne 用 Edge TTS 合成單段，回 SpeechSegment。
func (a *App) EdgeSynthesizeOne(text, lang, voice, speed string) (tts.SpeechSegment, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 60*time.Second)
	defer cancel()
	return tts.SynthesizeOne(ctx, text, lang, voice, speed)
}

// SplitForSpeech 切分長文。
func (a *App) SplitForSpeech(text string) []string {
	return tts.SplitForSpeech(text)
}

// TTSVoiceOptions 列 Edge 語音。
func (a *App) TTSVoiceOptions(lang string) []tts.VoiceOption {
	return tts.VoiceOptions(lang)
}

// OpenExternal 用系統預設瀏覽器開網址（設定頁連結提示用）。
func (a *App) OpenExternal(url string) error {
	if url == "" {
		return fmt.Errorf("空網址")
	}
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Start()
}

// LogFrontend 把前端未處理錯誤寫進 go.log（GUI 版沒有 devtools，
// 排障時「按鈕全沒反應」這類 JS 中斷就能從日誌看到）。
func (a *App) LogFrontend(msg string) {
	log.Printf("[frontend] %s", msg)
}

var externalMpvPath string // 首次找到 mpv 後快取
var externalMu sync.Mutex
var externalProc *exec.Cmd // 目前由本 APP 啟動的外部播放器（供停止用）

// findMpv 找 mpv.exe：程式目錄 → C:\Program Files\mpv → C:\mpv → PATH。
func findMpv() string {
	if externalMpvPath != "" {
		return externalMpvPath
	}
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(exe), "mpv.exe")
		if _, err := os.Stat(cand); err == nil {
			externalMpvPath = cand
			return cand
		}
	}
	for _, cand := range []string{
		`C:\Program Files\mpv\mpv.exe`,
		`C:\mpv\mpv.exe`,
	} {
		if _, err := os.Stat(cand); err == nil {
			externalMpvPath = cand
			return cand
		}
	}
	if p, err := exec.LookPath("mpv"); err == nil {
		externalMpvPath = p
		return p
	}
	return ""
}

// EdgePlayExternal 把 base64 mp3 寫到 %TEMP%，交給外部播放器（mpv 或系統預設）。
// player："mpv" 或 "system"；找不到 mpv 時自動退回系統預設。
func (a *App) EdgePlayExternal(audioBase64, player string) error {
	data, err := base64.StdEncoding.DecodeString(audioBase64)
	if err != nil {
		return fmt.Errorf("音訊解碼失敗: %v", err)
	}
	// 清舊暫存檔，避免無限累積
	tmpDir := os.TempDir()
	if olds, _ := filepath.Glob(filepath.Join(tmpDir, "gt_edge_*.mp3")); len(olds) > 0 {
		for _, f := range olds {
			_ = os.Remove(f)
		}
	}
	name := filepath.Join(tmpDir, fmt.Sprintf("gt_edge_%d.mp3", time.Now().UnixMilli()))
	if err := os.WriteFile(name, data, 0644); err != nil {
		return fmt.Errorf("寫暫存檔失敗: %v", err)
	}
	if player == "mpv" {
		mpv := findMpv()
		if mpv == "" {
			log.Printf("[player] 找不到 mpv.exe，改用系統預設播放器: %s", name)
			player = "system"
		} else {
			cmd := exec.Command(mpv, name, "--no-video", "--really-quiet", "--idle=no")
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			if err := cmd.Start(); err != nil {
				return fmt.Errorf("啟動 mpv 失敗: %v", err)
			}
			externalMu.Lock()
			externalProc = cmd
			externalMu.Unlock()
			log.Printf("[player] mpv 播放: %s", name)
			return nil
		}
	}
	// system：start.exe 開系統預設播放器
	cmd := exec.Command("cmd", "/c", "start", "", name)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("啟動系統播放器失敗: %v", err)
	}
	log.Printf("[player] 系統預設播放: %s", name)
	return nil
}

// StopExternalSpeak 關閉由本 APP 啟動的 mpv。
func (a *App) StopExternalSpeak() error {
	externalMu.Lock()
	p := externalProc
	externalMu.Unlock()
	if p != nil {
		return p.Process.Kill()
	}
	return nil
}

// ClearTTSCache 清 Edge TTS 快取。
func (a *App) ClearTTSCache() error {
	return tts.ClearCache()
}

// ListFonts 列出系統安裝的字型（DirectWrite，Word/Excel 風格的在地化名稱）。
func (a *App) ListFonts() ([]string, error) {
	fonts := ListFontsDirectWrite()
	if fonts == nil {
		return []string{}, nil
	}
	return fonts, nil
}
