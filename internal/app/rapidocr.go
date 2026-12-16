// Package app — RapidOCR（PP-OCR ONNX）OCR 引擎。
// purego 後端：執行期載入下載的 libRapidOcrOnnx.dll（免 C 工具鏈）。
// 引擎庫與模型由 RapidOCRDownload 從 GitHub/ModelScope 下載到
// %APPDATA%\GoTranslate\rapidocr\，之後離線可用。
package app

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chennqqi/go-rapidocr/pkg/rapidocr"
)

const (
	rapidTag      = "v0.1.2"
	rapidLibURL   = "https://github.com/chennqqi/go-rapidocr/releases/download/" + rapidTag + "/lib-windows-x64.tar.gz"
	rapidModelURL = "https://www.modelscope.cn/models/RapidAI/RapidOCR/resolve/master/"
	// mobile 階層：PP-OCRv4 det/cls/rec + v1 詞表，共 ~16MB，CPU ~0.8s/圖。
	rapidDetModel  = "onnx/PP-OCRv4/det/ch_PP-OCRv4_det_mobile.onnx"
	rapidClsModel  = "onnx/PP-OCRv4/cls/ch_ppocr_mobile_v2.0_cls_mobile.onnx"
	rapidRecModel  = "onnx/PP-OCRv4/rec/ch_PP-OCRv4_rec_mobile.onnx"
	rapidDict      = "paddle/PP-OCRv4/rec/ch_PP-OCRv4_rec_mobile/ppocr_keys_v1.txt"
)

// RapidDir 回傳 RapidOCR 引擎與模型目錄（%APPDATA%\GoTranslate\rapidocr）。
func RapidDir() string {
	roaming := os.Getenv("APPDATA")
	if roaming == "" {
		home, _ := os.UserHomeDir()
		roaming = filepath.Join(home, "AppData", "Roaming")
	}
	d := filepath.Join(roaming, "GoTranslate", "rapidocr")
	_ = os.MkdirAll(d, 0755)
	return d
}

// rapidRequiredFiles 是 RapidOCR 可用所需檔案。
// 注意：onnxruntime 解包出來是帶版本號的 onnxruntime-1.20.dll，
// 舊版寫死 onnxruntime.dll 會永遠判「未下載」（2026-12-16 事故）。
// 只檢查核心檔案；onnxruntime 缺時引擎初始化會回報清楚錯誤。
func rapidRequiredFiles() []string {
	return []string{
		"libRapidOcrOnnx.dll",
		"ch_PP-OCRv4_det_mobile.onnx",
		"ch_ppocr_mobile_v2.0_cls_mobile.onnx",
		"ch_PP-OCRv4_rec_mobile.onnx",
		"ppocr_keys_v1.txt",
	}
}

// RapidAvailable 回傳引擎 DLL 與模型是否齊備（下載完成）。
func RapidAvailable() bool {
	d := RapidDir()
	for _, f := range rapidRequiredFiles() {
		if _, err := os.Stat(filepath.Join(d, f)); err != nil {
			return false
		}
	}
	return true
}

// RapidOCRDownload 下載引擎庫（tar.gz，約 32MB）與 mobile 模型（約 16MB）到 RapidDir。
// 已存在的檔案跳過，可重複呼叫（等於續傳）。logLine 回傳目前動作（前端 toast 用）。
func RapidOCRDownload(progress func(string)) error {
	d := RapidDir()
	client := &http.Client{Timeout: 10 * time.Minute}
	say := func(s string) {
		log.Printf("[rapidocr] %s", s)
		if progress != nil {
			progress(s)
		}
	}

	// 1) 引擎庫 tar.gz（含 libRapidOcrOnnx.dll 與 onnxruntime.dll）
	libPath := filepath.Join(d, "lib-windows-x64.tar.gz")
	if _, err := os.Stat(libPath); err != nil || fileSize(libPath) < 1024 {
		say("下載引擎庫 lib-windows-x64.tar.gz（約 32MB）…")
		if err := downloadFile(client, rapidLibURL, libPath); err != nil {
			return err
		}
		say("解包引擎庫…")
		if err := untarGzFlat(libPath, d); err != nil {
			return fmt.Errorf("解包引擎庫失敗: %v", err)
		}
	}

	// 2) 模型與詞表
	remote := []string{rapidDetModel, rapidClsModel, rapidRecModel, rapidDict}
	for _, rel := range remote {
		name := filepath.Base(rel)
		dst := filepath.Join(d, name)
		if fileSize(dst) > 1024 {
			continue // 已存在
		}
		say("下載模型 " + name + "…")
		if err := downloadFile(client, rapidModelURL+rel, dst); err != nil {
			return err
		}
	}
	// 詞表可能帶 CRLF，Windows 純文字讀取會把 \r 吃掉；統一正規化成 LF。
	if err := stripCRLF(filepath.Join(d, "ppocr_keys_v1.txt")); err != nil {
		log.Printf("[rapidocr] 詞表正規化跳過: %v", err)
	}
	say("RapidOCR 引擎與模型下載完成")
	return nil
}

// RapidOCRDownloadApp 是 Wails binding：下載 RapidOCR 引擎與模型。
// 回傳目前狀態字串給前端顯示（「已完成」或動作中）。
func (a *App) RapidOCRDownload() error {
	if RapidAvailable() {
		return nil // 已下載
	}
	return RapidOCRDownload(nil)
}

// RapidAvailableApp 回傳 RapidOCR 是否已下載完成（前端開設定頁時顯示狀態）。
func (a *App) RapidAvailable() bool {
	return RapidAvailable()
}

// b64ToBytes 解 base64（可帶 data: 前綴），支援 standard 與 url-safe 字元。
func b64ToBytes(s string) ([]byte, error) {
	if i := strings.Index(s, ","); i >= 0 && strings.HasPrefix(s, "data:") {
		s = s[i+1:]
	}
	if raw, err := base64.StdEncoding.DecodeString(s); err == nil {
		return raw, nil
	}
	if raw, err := base64.URLEncoding.DecodeString(s); err == nil {
		return raw, nil
	}
	return nil, fmt.Errorf("圖片 base64 解碼失敗")
}

// rapidEngine 是惰性建立的 RapidOCR 引擎（首次使用時初始化）。
var rapidEngine rapidocr.Engine

// rapidOCRFromBytes 用 RapidOCR 引擎辨識圖片 byte，回傳全文（引擎惰性初始化）。
// 注意：這是 package-level 核心函式；Wails binding 層（OCRBase64/OCRImage）
// 不帶 context 參數，由 a.ctx 在 binding 端建立 timeout 後傳入。
func rapidOCRFromBytes(ctx context.Context, raw []byte) (string, error) {
	if len(raw) == 0 {
		return "", fmt.Errorf("圖片資料為空")
	}
	if !RapidAvailable() {
		return "", fmt.Errorf("RapidOCR 引擎未下載，請先在設定頁「下載 RapidOCR」")
	}
	d := RapidDir()
	if rapidEngine == nil {
		cfg := rapidocr.DefaultConfig()
		cfg.Backend = rapidocr.BackendPureGo // 免 C 工具鏈，執行期載入 DLL
		cfg.LibraryPath = filepath.Join(d, "libRapidOcrOnnx.dll")
		cfg.ModelDir = d
		e, err := rapidocr.New(cfg)
		if err != nil {
			return "", fmt.Errorf("RapidOCR 引擎初始化失敗: %v", err)
		}
		rapidEngine = e
		log.Printf("[rapidocr] 引擎初始化完成")
	}
	res, err := rapidEngine.DetectBytes(ctx, raw, &rapidocr.Param{MaxSideLen: 1024, DoAngle: true, MostAngle: true})
	if err != nil {
		return "", fmt.Errorf("RapidOCR 辨識失敗: %v", err)
	}
	text := strings.TrimSpace(res.String())
	if text == "" {
		return "", fmt.Errorf("圖片中未偵測到文字")
	}
	return text, nil
}

// downloadFile 下載 url 到 dst（經 .part 暫存檔再改名，避免半套檔）。
func downloadFile(client *http.Client, url, dst string) error {
	resp, err := client.Get(url)
	if err != nil {
		return fmt.Errorf("下載 %s 失敗: %v", filepath.Base(url), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下載 %s 回傳 HTTP %d", filepath.Base(url), resp.StatusCode)
	}
	tmp := dst + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, resp.Body); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	out.Close()
	return os.Rename(tmp, dst)
}

// untarGzFlat 解 tar.gz，把所有常規檔展平到 dst（tar 內可能帶 lib/<plat>/ 前綴）。
func untarGzFlat(path, dst string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		out, err := os.Create(filepath.Join(dst, filepath.Base(hdr.Name)))
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, tr); err != nil {
			out.Close()
			return err
		}
		out.Close()
	}
	return nil
}

// stripCRLF 把檔案換行正規化成 LF（PP-OCR 詞表需要，否則每個字元多一個 \r）。
func stripCRLF(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !strings.Contains(string(data), "\r") {
		return nil
	}
	return os.WriteFile(path, []byte(strings.ReplaceAll(string(data), "\r\n", "\n")), 0644)
}

func fileSize(p string) int64 {
	fi, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return fi.Size()
}
