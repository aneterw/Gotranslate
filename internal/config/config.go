// Package config 管理 GoTranslate 的設定檔。
// 存放位置：%APPDATA%\GoTranslate\config.json
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// ServiceConfig 描述單一翻譯服務的設定。
type ServiceConfig struct {
	Enabled  bool   `json:"enabled"`
	Key      string `json:"key,omitempty"`      // BYOK 服務的 API key
	Endpoint string `json:"endpoint,omitempty"` // 可選端點覆寫
	Region   string `json:"region,omitempty"`   // 區域（微軟用）
}

// LLMConfig 是 OpenAI 相容端點（AI 翻譯 / 在地 Ollama）的設定。
type LLMConfig struct {
	BaseURL     string   `json:"base_url"`
	APIKey      string   `json:"api_key"`
	Model       string   `json:"model"`
	Temperature *float64 `json:"temperature,omitempty"`
}

// LLMTemperatureValue 回傳溫度；nil 用預設 0.3。
func (c *LLMConfig) LLMTemperatureValue() float64 {
	if c.Temperature == nil {
		return 0.3
	}
	v := *c.Temperature
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// OllamaConfig 是在地 Ollama 模型的設定。
type OllamaConfig struct {
	BaseURL string `json:"base_url"` // 預設 http://localhost:11434
	Model   string `json:"model"`    // 翻譯模型，例如 "llama3.2"
}

// ListModels 回傳模型 id（由前端填入，供 UI 顯示；非即時偵測）。
func (o *OllamaConfig) ListModels() []string {
	if o.Model == "" {
		return nil
	}
	return []string{o.Model}
}

// TTSConfig 是語音合成設定。
// SAPI 與 Edge 兩套語音分開保存，互不覆蓋：
// SAPI 用 Voice/VoiceZh/VoiceEn/VoiceJa，Edge TTS 用 EdgeVoice。
type TTSConfig struct {
	Engine    string `json:"engine"`     // "edge"（Edge TTS 串流）或 "sapi"（系統音）
	VoiceMode string `json:"voice_mode"` // SAPI：「auto」「fixed」「per_lang」
	Voice     string `json:"voice"`      // SAPI 預設語音（VoiceMode=fixed 時使用）
	VoiceZh   string `json:"voice_zh"`   // SAPI 中文語音
	VoiceEn   string `json:"voice_en"`   // SAPI 英文語音
	VoiceJa   string `json:"voice_ja"`   // SAPI 日文語音
	EdgeVoice string `json:"edge_voice"` // Edge TTS 語音（如 "zh-CN-YunyangNeural"；空 = auto）
	Player    string `json:"player"`     // Edge 播放方式："webview"（內建）、"mpv"（外部 mpv）、"system"（系統預設播放器）
	Speed     string `json:"speed"`      // 預設 "1.15"
}

// Config 是 GoTranslate 的完整設定。
type Config struct {
	// 介面
	AlwaysOnTop bool    `json:"always_on_top"`
	Language    string  `json:"language"`    // UI 語言，預設 "zh-TW"
	FontFamily  string  `json:"font_family"` // 介面字型，空 = 系統預設
	Zoom        float64 `json:"ui_zoom"`     // 介面放大倍率 1.0–1.3（步 0.05），預設 1.0

	// 翻譯
	AutoTranslate bool                     `json:"auto_translate"` // 自動翻譯（輸入即翻）
	NaturalMode   bool                     `json:"natural_mode"`   // 自然翻譯 vs 自動翻譯
	SourceLang    string                   `json:"source_lang"`    // "" = 自動偵測
	TargetLang    string                   `json:"target_lang"`    // 預設 "zh-Hant"
	Services      map[string]ServiceConfig `json:"services"`       // 各服務設定

	// 本地模型
	Ollama OllamaConfig `json:"ollama"`

	// OCR 引擎："windows"（Windows.Media.Ocr 內建）或 "rapid"（RapidOCR/PP-OCR，需下載）
	OcrEngine string `json:"ocr_engine"`

	// AI 翻譯（OpenAI 相容端點）
	LLM LLMConfig `json:"llm"`

	// 朗讀
	TTS TTSConfig `json:"tts"`

	// 歷史
	HistoryLimit int `json:"history_limit"` // 預設 200

	// 啟動與快捷鍵
	RunAtStartup bool   `json:"run_at_startup"` // 開機時自動載入（HKCU Run 鍵）
	StartupMode  string `json:"startup_mode"`   // "window"（顯示主畫面）或 "tray"（隱藏到托盤）
	HotkeyMain   string `json:"hotkey_main"`    // 主畫面快捷鍵，預設 "Alt+="
	HotkeyShot   string `json:"hotkey_shot"`    // 截圖快捷鍵，預設 "Alt+-"

	// 關閉視窗行為
	CloseBehavior string `json:"close_behavior"` // "ask"（每次彈三選一）/ "exit" / "tray" / "minimize"（記住後直接做）
}

var defaultConfig = Config{
	AlwaysOnTop:   false,
	Language:      "zh-TW",
	FontFamily:    "",
	Zoom:          1.0,
	AutoTranslate: true,
	NaturalMode:   false,
	SourceLang:    "", // 自動偵測
	TargetLang:    "zh-Hant",
	// 預設「顯示在介面」的免費引擎：Google、彩雲。其餘（金山/微軟內建/Yandex/
	// 微軟 BYOK/DeepL/Ollama/AI）可在設定頁勾選後顯示。
	Services: map[string]ServiceConfig{
		"google":    {Enabled: true},
		"caiyun":    {Enabled: true},
		"kingsoft":  {Enabled: false},
		"msedge":    {Enabled: false},
		"yandex":    {Enabled: false},
		"microsoft": {Enabled: false},
		"deepl":     {Enabled: false},
		"ollama":    {Enabled: false},
		"ai":        {Enabled: false},
	},
	Ollama: OllamaConfig{
		BaseURL: "http://localhost:11434",
		Model:   "llama3.2",
	},
	OcrEngine: "windows",
	TTS: TTSConfig{
		Engine:    "sapi",
		VoiceMode: "auto",
		Voice:     "auto",
		VoiceZh:   "",
		VoiceEn:   "",
		VoiceJa:   "",
		EdgeVoice: "",
		Player:    "webview",
		Speed:     "1.15",
	},
	HistoryLimit:  200,
	RunAtStartup:  false,
	StartupMode:   "window",
	HotkeyMain:    "Alt+=",
	HotkeyShot:    "Alt+-",
	CloseBehavior: "ask",
}

const configFileName = "config.json"

var configMu sync.Mutex

// ConfigPath 回傳設定檔的完整路徑。
func ConfigPath() string {
	roaming := os.Getenv("APPDATA")
	if roaming == "" {
		home, _ := os.UserHomeDir()
		roaming = filepath.Join(home, "AppData", "Roaming")
	}
	appDir := filepath.Join(roaming, "GoTranslate")
	_ = os.MkdirAll(appDir, 0755)
	return filepath.Join(appDir, configFileName)
}

// Load 讀取設定檔；不存在時回傳預設值。
func Load() (*Config, error) {
	configMu.Lock()
	defer configMu.Unlock()

	path := ConfigPath()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			cfg := defaultConfig
			return &cfg, nil
		}
		return nil, err
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		cfg := defaultConfig
		return &cfg, nil
	}

	// 補上預設值
	if cfg.Language == "" {
		cfg.Language = defaultConfig.Language
	}
	if cfg.Zoom <= 0 {
		cfg.Zoom = defaultConfig.Zoom
	}
	if cfg.TargetLang == "" {
		cfg.TargetLang = defaultConfig.TargetLang
	}
	if cfg.HistoryLimit <= 0 {
		cfg.HistoryLimit = defaultConfig.HistoryLimit
	}
	if cfg.TTS.Speed == "" {
		cfg.TTS.Speed = defaultConfig.TTS.Speed
	}
	if cfg.TTS.Voice == "" {
		cfg.TTS.Voice = "auto"
	}
	if cfg.TTS.VoiceMode == "" {
		cfg.TTS.VoiceMode = defaultConfig.TTS.VoiceMode
	}
	if cfg.TTS.VoiceZh == "" {
		cfg.TTS.VoiceZh = defaultConfig.TTS.VoiceZh
	}
	if cfg.TTS.VoiceEn == "" {
		cfg.TTS.VoiceEn = defaultConfig.TTS.VoiceEn
	}
	if cfg.TTS.VoiceJa == "" {
		cfg.TTS.VoiceJa = defaultConfig.TTS.VoiceJa
	}
	if cfg.TTS.Engine == "" {
		cfg.TTS.Engine = defaultConfig.TTS.Engine
	}
	if cfg.TTS.EdgeVoice == "" {
		cfg.TTS.EdgeVoice = defaultConfig.TTS.EdgeVoice
	}
	if cfg.TTS.Player == "" {
		cfg.TTS.Player = defaultConfig.TTS.Player
	}
	if cfg.Ollama.BaseURL == "" {
		cfg.Ollama.BaseURL = defaultConfig.Ollama.BaseURL
	}
	if cfg.Services == nil {
		cfg.Services = defaultConfig.Services
	}
	if cfg.OcrEngine == "" {
		cfg.OcrEngine = defaultConfig.OcrEngine
	}
	if cfg.StartupMode == "" {
		cfg.StartupMode = defaultConfig.StartupMode
	}
	if cfg.HotkeyMain == "" {
		cfg.HotkeyMain = defaultConfig.HotkeyMain
	}
	if cfg.HotkeyShot == "" {
		cfg.HotkeyShot = defaultConfig.HotkeyShot
	}
	// close_behavior 缺省＝"ask"（每次彈提示）。舊檔無此欄位＝從未存過，補回 ask；
	// 一旦有值（ask/exit/tray/minimize）就以檔案為準。
	if cfg.CloseBehavior == "" {
		cfg.CloseBehavior = defaultConfig.CloseBehavior
	}

	return &cfg, nil
}

// Save 把設定寫回磁碟。寫入前先保留上一份為 .bak，
// 避免表單空值覆蓋或不小心重設後完全找不回原本設定。
func (c *Config) Save() error {
	configMu.Lock()
	defer configMu.Unlock()

	path := ConfigPath()
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if old, err := os.ReadFile(path); err == nil && len(old) > 0 {
		_ = os.WriteFile(path+".bak", old, 0644)
	}
	return os.WriteFile(path, data, 0644)
}

// RestoreFromBackup 用上一份備份（.bak）還原 config.json。
func RestoreFromBackup() error {
	configMu.Lock()
	defer configMu.Unlock()

	path := ConfigPath()
	data, err := os.ReadFile(path + ".bak")
	if err != nil {
		return fmt.Errorf("沒有可用的備份設定: %v", err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("備份設定損毀: %v", err)
	}
	return os.WriteFile(path, data, 0644)
}

// Default 回傳預設設定的副本。
func Default() *Config {
	return &defaultConfig
}
