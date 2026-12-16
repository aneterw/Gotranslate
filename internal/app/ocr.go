// Package app — Windows.Media.Ocr OCR 輔助。
// 用系統內建的 Windows.Media.Ocr 引擎（Windows 10 1703+ 內建，免額外模型），
// 透過 PowerShell 的 WinRT 投影呼叫；另一引擎為 RapidOCR（見 rapidocr.go）。
package app

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gotranslate/internal/config"
)

// ocrPS 是呼叫 Windows.Media.Ocr 的 PowerShell 腳本。
// 讀取環境變數 GT_OCR_IMG（圖片路徑）與 GT_OCR_LANG（OCR 語言，可空）。
// 把辨識出的文字送到 stdout。
const ocrPS = `
$ErrorActionPreference = "Stop"
# 透過 WinRT 投影載入 Windows.Media.Ocr（Windows 10 1703+ 內建）
$add = @'
using System;
using System.Runtime.InteropServices.WindowsRuntime;
using System.Threading.Tasks;
using Windows.Media.Ocr;
using Windows.Graphics.Imaging;
using Windows.Storage;

public class OcrHelper
{
    public static string Recognize(string path, string lang)
    {
        Task<string> t = RecognizeAsync(path, lang);
        t.Wait();
        return t.Result;
    }
    static async Task<string> RecognizeAsync(string path, string lang)
    {
        var file = await StorageFile.GetFileFromPathAsync(path);
        var decoder = await BitmapDecoder.DecodeAsync(file);
        OcrEngine engine;
        if (!string.IsNullOrEmpty(lang))
            engine = OcrEngine.TryCreateFromLanguage(new Windows.Globalization.Language(lang));
        if (engine == null)
            engine = OcrEngine.RecognizeWithUserProfile();
        var result = await engine.RecognizeAsync(decoder);
        return result.Text;
    }
}
'@
[void][Reflection.Assembly]::Load("System.Runtime.WindowsRuntime")
$null = [Windows.Media.Ocr.OcrEngine, Windows.Media.Ocr, ContentType = WindowsRuntime]
$null = [Windows.Graphics.Imaging.BitmapDecoder, Windows.Graphics.Imaging, ContentType = WindowsRuntime]
$null = [Windows.Storage.StorageFile, Windows.Storage, ContentType = WindowsRuntime]

# 把 C# 型別匯入 PS 較複雜；改用 PS 原生 WinRT 型別直譯
$imgPath = $env:GT_OCR_IMG
$ocrlang = $env:GT_OCR_LANG

$file = [Windows.Storage.StorageFile]::GetFileFromPathAsync($imgPath).GetAwaiter().GetResult()
$decoder = [Windows.Graphics.Imaging.BitmapDecoder]::DecodeAsync($file).GetAwaiter().GetResult()

$engine = $null
if ($ocrlang) {
    $engine = [Windows.Media.Ocr.OcrEngine]::TryCreateFromLanguage([Windows.Globalization.Language]::new($ocrlang))
}
if ($null -eq $engine) {
    $engine = [Windows.Media.Ocr.OcrEngine]::RecognizeWithUserProfile()
}
$result = $engine.RecognizeAsync($decoder).GetAwaiter().GetResult()
Write-Output $result.Text
`

// OCRImage 依 config.OcrEngine 把圖片路徑 OCR 成文字。
// "rapid" 走 RapidOCR（需已下載引擎與模型），否則走 Windows.Media.Ocr。
// 注意：Wails binding 不接受 context.Context 參數（會被當成 JS 輸入參數計數），
// 一律從 a.ctx 內部建立 timeout context。
func (a *App) OCRImage(imgPath, lang string) (string, error) {
	if imgPath == "" {
		return "", fmt.Errorf("圖片路徑為空")
	}
	if _, err := os.Stat(imgPath); err != nil {
		return "", fmt.Errorf("圖片不存在: %v", err)
	}
	ctx, cancel := context.WithTimeout(a.ctx, 120*time.Second)
	defer cancel()
	// RapidOCR 引擎：讀檔 byte 直接辨識（比 Windows 內建準）
	if cfg, err := config.Load(); err == nil && cfg.OcrEngine == "rapid" {
		data, err := os.ReadFile(imgPath)
		if err != nil {
			return "", err
		}
		return rapidOCRFromBytes(ctx, data)
	}
	return a.ocrWindowsPath(ctx, imgPath, lang)
}

// ocrWindowsPath 用 Windows.Media.Ocr 辨識圖片路徑。
func (a *App) ocrWindowsPath(ctx context.Context, imgPath, lang string) (string, error) {

	// 用 powershell.exe 跑 WinRT OCR 腳本（Windows 內建）。
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", ocrPS)
	cmd.Env = append(os.Environ(),
		"GT_OCR_IMG="+imgPath,
		"GT_OCR_LANG="+lang,
	)
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return "", fmt.Errorf("Windows OCR 失敗: %s", strings.TrimSpace(string(ee.Stderr)))
		}
		return "", fmt.Errorf("啟動 OCR 失敗: %v", err)
	}
	text := strings.TrimSpace(string(out))
	if text == "" {
		return "", fmt.Errorf("圖片中未偵測到文字")
	}
	return text, nil
}

// OCRBase64 把 base64 圖片（可帶 data: 前綴）OCR 成文字。
// 依 config.OcrEngine 分派：
//   - "windows"（預設）：Windows.Media.Ocr
//   - "rapid"：RapidOCR（PP-OCR ONNX，需先下載引擎與模型）
// 注意：Wails binding 方法「不要」帶 context.Context 參數 — 此版本 Wails 會
// 把 ctx 當成 JS 輸入參數計數（OCRBase64 曾因此報 "received 2, expected 3"）。
// timeout context 一律從 a.ctx 內部建立。
func (a *App) OCRBase64(b64, lang string) (string, error) {
	engine := "windows"
	if cfg, err := config.Load(); err == nil && cfg.OcrEngine != "" {
		engine = cfg.OcrEngine
	}
	ctx, cancel := context.WithTimeout(a.ctx, 120*time.Second)
	defer cancel()
	if engine == "rapid" {
		raw, err := b64ToBytes(b64)
		if err != nil {
			return "", err
		}
		return rapidOCRFromBytes(ctx, raw)
	}
	return a.ocrWindows(ctx, b64, lang)
}

// ocrWindows 用 Windows.Media.Ocr 辨識（原 OCRBase64 主路徑）。
func (a *App) ocrWindows(ctx context.Context, b64, lang string) (string, error) {
	if i := strings.Index(b64, ","); i >= 0 && strings.HasPrefix(b64, "data:") {
		b64 = b64[i+1:]
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		if raw, err = base64.URLEncoding.DecodeString(b64); err != nil {
			return "", fmt.Errorf("圖片 base64 解碼失敗: %v", err)
		}
	}
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("gt_ocr_%d.png", time.Now().UnixNano()))
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return "", err
	}
	defer os.Remove(tmp)
	return a.ocrWindowsPath(ctx, tmp, lang)
}

// 舊的 Ollama 多模態 OCR 備援（OCRWithOllama / ocrWithOllama）已移除：
// 視覺模型 6GB 太重、且需另裝 Ollama 軟體。OCR 只做 Windows 內建與 RapidOCR 兩層。

func clipStr(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
