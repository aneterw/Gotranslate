# GoTranslate

> 文字翻譯 ＋ 圖片 OCR ＋ 語音朗讀工具（Windows 桌面 APP）
> A text translation + image OCR + speech tool for Windows desktop.

**語言 / Language**: [繁體中文](#zh) ｜ [English](#en)

---

## <a id="zh"></a>繁體中文

### 簡介

GoTranslate 是一款 Windows 桌面翻譯工具，基於 **Wails v2 + Go** 建構（後端 Go，前端 HTML/CSS/JS 單頁 UI），功能包括：

- **多引擎文字翻譯**：Google、彩雲（免 key 免費端點）；微軟、DeepL（自備 Key）；金山；Ollama 在地模型；AI（OpenAI 相容端點）
- **圖片文字識別（OCR）**：兩種引擎可選——Windows 內建（免下載）或 **RapidOCR**（PP-OCR，設定頁一鍵下載模型，離線可用）；支援「導入圖片」與「APP 內建截圖選區」兩種方式
- **雙引擎語音朗讀**：SAPI（系統自然語音，即時）與 Edge TTS（神經語音，需網路）；SAPI／Edge 語音各自獨立保存、互不覆蓋；Edge 可選內建 WebView、MPV 外部播放器或系統預設播放器
- **翻譯歷史**：可設定保留筆數（預設 300），banner 卡片逐筆排列，點選即回填並翻譯
- **設定自動持久化**：所有選擇（服務勾選、Key、語音、字型等）存於本地 JSON，重開 APP 完整還原
- **單實例保護**：重複啟動直接提示退出，避免多開互相覆蓋設定
- **完整日誌**：GUI 版亦將運行日誌寫入 `%APPDATA%\GoTranslate\go.log`，便於排障

### 功能一覽（工具列，自左而右）

| 按鍵 | 功能 |
|---|---|
| 置頂 | 視窗置頂（AlwaysOnTop） |
| 剪貼簿 | 剪貼簿監聽／一鍵讀取翻譯 |
| 自動 | 自動翻譯（勾選引擎並行，全部並排顯示） |
| 文本變式 | 選取畫面既有文字填入來源框（非 OCR） |
| 圖片翻譯 | 導入圖片 → OCR 識別 → 填入輸入框 |
| 相機（截圖翻譯） | APP 內建截圖：隱藏本視窗 → 截全螢幕 → 拖框選區 → OCR 填入輸入框（Esc 取消） |
| 清空 | 清空輸入框 |
| 停止 | 停止朗讀 |
| 歷史 | 歷史面板（點選回填／單刪／全清） |
| 服務快選 | 自動／Google／彩雲／微軟／DeepL／金山／Ollama／AI 輪換 |
| 設定 | 全功能設定頁 |

### 安裝

- 從 [Releases](../../releases) 下載 v0.7.0 安裝程式（Inno Setup，安裝過程須勾選同意授權條款），或下載便攜版 `gotranslate.exe` 直接執行（免安裝）

執行後，設定與歷史存放於 `%APPDATA%\GoTranslate\`：

```
config.json      # 全部設定
history.json     # 翻譯歷史
go.log           # 運行日誌
rapidocr\        # RapidOCR 引擎與模型（設定頁「下載 RapidOCR」產生）
```

### 使用流程

1. **設定頁**（齒輪）：勾選要顯示在介面的翻譯服務；填微軟／DeepL 的 Key；選 TTS 引擎（SAPI／Edge）與播放器；選 OCR 引擎（Windows 內建／RapidOCR，選 RapidOCR 後點「下載」）
2. 輸入文字 → 自動翻譯（或按「翻譯」）；各勾選引擎並排顯示結果與時耗
3. 失敗時結果欄顯示**簡短原因**（429 限流、403 無權限、逾時等），不印冗長錯誤
4. 按「朗讀」播放譯文；再按一次停止（含外部 MPV）
5. 截圖翻譯：按相機 → 全螢幕顯示截圖 → 拖框選文字區 → 放開即自動識別填入

### 從原始碼建置

前置：Go 1.21+、Windows、倉庫內之 `patch/go-webview2` 補丁目錄（勿刪——`go.mod` 的 `replace` 指向它）。

```powershell
# 正式建置（GUI，無主控台）
go build -tags "production,rapidocr_nocgo" -ldflags "-H windowsgui -s -w" -o gotranslate.exe .

# 除錯版（終端可見 log）
go build -tags "production,rapidocr_nocgo" -o gotranslate_console.exe .
```

> 注意：
> - **必須**帶 `production` tag，否則啟動會彈 Wails「correct build tags」錯誤框
> - **必須**帶 `rapidocr_nocgo` tag：RapidOCR 走 purego 後端（執行期載入 DLL），不用 C 工具鏈
> - 圖示更新後需先重建資源：`windres -i icon.rc -o rsrc.syso -O coff -F pe-x86-64`

### 架構

```
internal/translate    # Google／彩雲／金山／微軟／DeepL 免費與 BYOK 端點 ＋ 簡繁轉換
internal/llm          # Ollama 在地模型 ＋ OpenAI 相容 AI 端點
internal/tts          # SAPI（COM）＋ Edge TTS（WebSocket Sec-MS-GEC v2 令牌，golden 測試驗證）
internal/history      # FIFO 歷史（啟動時依 config.HistoryLimit 設上限）
internal/config       # %APPDATA%\GoTranslate\config.json 存取（.bak 備份）
internal/app          # Wails binding：翻譯／OCR／截圖／朗讀／剪貼簿／歷史／單實例
frontend/             # 單頁 UI（app.js ＋ index.html ＋ style.css）
patch/go-webview2     # go-webview2 本地補丁（Focus 暫態 COM 錯誤不殺行程）
```

### 感謝

GoTranslate 基於以下免費開源專案與技術，特此感謝：

- [Wails](https://wails.io)（wailsapp/wails v2）— Go 桌面應用框架
- [go-webview2](https://github.com/wailsapp/go-webview2) — WebView2 後端（本倉庫 `patch/` 內含 Focus 暫態錯誤補丁）
- [kbinani/screenshot](https://github.com/kbinani/screenshot) — 內建截圖（多螢幕／DPI）
- [go-rapidocr](https://github.com/chennqqi/go-rapidocr) — RapidOCR Go 綁定
- [RapidOCR](https://github.com/RapidAI/RapidOCR) — PP-OCR 模型（PaddleOCR 系譜，Apache 2.0）
- [gorilla/websocket](https://github.com/gorilla/websocket) — Edge TTS 串流
- [ApesPlan/OpenCC-go](https://github.com/ApesPlan/OpenCC-go) — 簡繁轉換
- Python [edge-tts](https://github.com/rany2/edge-tts) — Sec-MS-GEC v2 令牌演算法之參考來源（1:1 移植並經 golden 測試驗證）
- Microsoft 開源專案：[Windows.Media.Ocr]、SAPI 語音合成、NaturalVoiceSAPIAdapter（gexgd0419）
- [STranslate](https://github.com/STranslate/STranslate) — 內建翻譯端點逆向參考（金山詞霸／Yandex／微軟內建之簽名演算法與 client 常數）
- [mpv](https://mpv.io) — Edge TTS 外部播放選項

### 授權

MIT（詳見 [LICENSE.md](LICENSE.md)）。**使用本軟體即表示同意其免責聲明**：翻譯／OCR 結果僅供參考；使用者自備之 API Key 自行負責；線上引擎會傳送文字至第三方服務，請勿輸入機密資料。

---

## <a id="en"></a>English

### Overview

GoTranslate is a Windows desktop translation app built with **Wails v2 + Go** (Go backend, HTML/CSS/JS single-page frontend). Features:

- **Multi-engine text translation**: Google, Caiyun (key-free), Microsoft & DeepL (BYOK), Kingsoft, Ollama (local models), AI (OpenAI-compatible endpoints)
- **Image OCR**: two engines — built-in Windows OCR (no download) or **RapidOCR** (PP-OCR, one-click model download in settings, works offline). Available via "import image" or the built-in screenshot-and-select flow
- **Dual TTS engines**: SAPI (system neural voices, instant) and Edge TTS (streaming neural voices). SAPI/Edge voice choices are stored separately; Edge playback can use the built-in WebView, an external MPV player, or the system default player
- **Translation history**: configurable retention (default 300 entries), shown as clickable banner cards
- **Persistent settings**: everything (service checks, keys, voices, fonts, …) is saved to local JSON and fully restored on relaunch
- **Single-instance guard**: duplicate launches exit with a notice, preventing config corruption
- **Full logging**: `go.log` under `%APPDATA%\GoTranslate\` (GUI builds too)

### Quick start (portable)

Download `gotranslate.exe` from [Releases](../../releases), run it, then open Settings (gear icon) to pick engines — translation is automatic as you type.

### Settings location

```
%APPDATA%\GoTranslate\
├── config.json     # all settings
├── history.json    # translation history
├── go.log          # runtime log
└── rapidocr\       # RapidOCR engine + models (downloaded on demand)
```

### Error messages

Failed translations show a short, human-readable cause in the result panel (e.g. `429 rate-limited`, `403 key not allowed`, `timeout`) instead of raw error dumps.

### Building from source

Prerequisites: Go 1.21+, Windows, and the `patch/go-webview2` directory (included in the repo — required by the `replace` directive in `go.mod`).

```powershell
# Release (GUI, no console)
go build -tags "production,rapidocr_nocgo" -ldflags "-H windowsgui -s -w" -o gotranslate.exe .

# Debug build (console log visible)
go build -tags "production,rapidocr_nocgo" -o gotranslate_console.exe .
```

> Notes:
> - The `production` build tag is **required** (without it Wails shows a "correct build tags" dialog on launch).
> - The `rapidocr_nocgo` tag forces the purego RapidOCR backend (runtime-loaded DLL, no C toolchain needed).
> - After changing `icon.ico`, rebuild the resource first: `windres -i icon.rc -o rsrc.syso -O coff -F pe-x86-64`

### Acknowledgments

GoTranslate builds on the following free open-source projects:

- [Wails](https://wails.io) (wailsapp/wails v2) — Go desktop app framework
- [go-webview2](https://github.com/wailsapp/go-webview2) — WebView2 backend (this repo's `patch/` carries a Focus transient-error patch)
- [kbinani/screenshot](https://github.com/kbinani/screenshot) — built-in screen capture (multi-monitor / DPI aware)
- [go-rapidocr](https://github.com/chennqqi/go-rapidocr) — RapidOCR Go bindings
- [RapidOCR](https://github.com/RapidAI/RapidOCR) — PP-OCR models (Apache 2.0)
- [gorilla/websocket](https://github.com/gorilla/websocket) — Edge TTS streaming
- [ApesPlan/OpenCC-go](https://github.com/ApesPlan/OpenCC-go) — Simplified/Traditional Chinese conversion
- Python [edge-tts](https://github.com/rany2/edge-tts) — reference implementation of the Sec-MS-GEC v2 token algorithm (ported 1:1 and golden-tested)
- Microsoft open components: Windows.Media.Ocr, SAPI, and NaturalVoiceSAPIAdapter (gexgd0419)
- [mpv](https://mpv.io) — optional external Edge TTS player

### License

MIT — see [LICENSE.md](LICENSE.md). **By using this software you agree to its disclaimer**: translation/OCR output is for reference only; you are responsible for any API keys you provide; online engines transmit your text to third-party services — do not enter confidential data.
