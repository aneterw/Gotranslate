// Package translate 提供免 key 的免費翻譯引擎（Google、彩雲）
// 以及 BYOK 引擎（微軟、DeepL），適用於小批量文字翻譯。
// 來源語言可自動偵測；目標語言依服務代碼映射。
package translate

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// 參數（沿用 YTGo 實測值，勿任意調動）
const (
	maxChunkChars = 2000
	requestGap    = 450 * time.Millisecond
	googleLineGap = 250 * time.Millisecond
	requestTimeout = 30 * time.Second
)

const browserUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36"

// httpClient 強制 HTTP/1.1（Go 預設 HTTPS 會升級 HTTP/2，Google 免費端點對 HTTP/2 可能限流）
var httpClient = &http.Client{
	Timeout: requestTimeout,
	Transport: &http.Transport{
		ForceAttemptHTTP2:     false,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          10,
		MaxIdleConnsPerHost:   5,
		IdleConnTimeout:       90 * time.Second,
		DisableKeepAlives:     false,
		DisableCompression:    false,
	},
}

// MicrosoftConfig 是微軟 Translator（BYOK）的憑證。
type MicrosoftConfig struct {
	Key      string
	Endpoint string
	Region   string
}

func (c MicrosoftConfig) IsValid() bool {
	return c.Key != "" && c.Endpoint != "" && c.Region != ""
}

// DeepLConfig 是 DeepL（BYOK）的憑證。
type DeepLConfig struct {
	Key      string
	Endpoint string // 可選，預設 api-free.deepl.com
}

func (c DeepLConfig) IsValid() bool {
	return c.Key != ""
}

func (c DeepLConfig) GetEndpoint() string {
	if c.Endpoint != "" {
		return c.Endpoint
	}
	return "https://api-free.deepl.com/v2/translate"
}

func httpPost(ctx context.Context, apiURL string, headers map[string]string, body string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s 回傳 %d: %s", apiURL, resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return data, nil
}

func httpGet(ctx context.Context, apiURL string, headers map[string]string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		body := strings.TrimSpace(string(data))
		if len(body) > 120 {
			body = body[:120] + "…"
		}
		return nil, fmt.Errorf("%s 回傳 %d: %s", apiURL, resp.StatusCode, body)
	}
	return data, nil
}

// --- Google ---------------------------------------------------------------

// googleRetry 對 Google 端點的暫時性錯誤（5xx/429/逾時）重試，
// 因為該免費端點偶爾回 500，重試通常可成功。
// 共試 2 次（首次 + 重試 1 次，間隔 400ms）；限流等錯誤重試 1 次仍會迅速放棄。
func googleRetry(ctx context.Context, fn func() error) error {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(400*attempt) * time.Millisecond):
			}
		}
		err := fn()
		if err == nil {
			return nil
		}
		lastErr = err
		if isPermanentErr(err) {
			break
		}
	}
	return lastErr
}

// isPermanentErr 判斷是否為不應重試的錯誤（語義錯誤、空結果等）。
// Google 回 HTML 錯誤頁（限流）或 4xx/5xx 暫時性錯誤值得重試。
func isPermanentErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	for _, s := range []string{"結果為空", "回應為空", "沒有可翻譯"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	// 4xx 永久錯誤不重試；429/5xx 是暫時性，重試。
	if strings.Contains(msg, "回傳 4") && !strings.Contains(msg, "回傳 429") {
		return true
	}
	if strings.Contains(msg, "HTTP 400") || strings.Contains(msg, "HTTP 403") || strings.Contains(msg, "HTTP 404") {
		return true
	}
	return false
}

// curlHTTPCode 從 curl 輸出（含 stderr）抓 "The requested URL returned error: NNN"，
// 轉成清楚的錯誤描述；抓不到回傳空字串。
func curlHTTPCode(output string) string {
	const marker = "The requested URL returned error:"
	i := strings.Index(output, marker)
	if i < 0 {
		return ""
	}
	code := strings.TrimSpace(output[i+len(marker):])
	if code == "" {
		return ""
	}
	return "HTTP " + code
}

// GoogleTranslate 將單行文字送 Google 免費端點翻譯。
// 用 curl.exe 子進程發出請求（TLS 指紋不同，較不容易被 Google 限流 429）。
// 回傳 (翻譯結果, 偵測到的語言代碼, error)。語言代碼僅在 from="auto" 時有值。
func GoogleTranslate(ctx context.Context, from, to, text string) (string, string, error) {
	if from == "" {
		from = "auto"
	}
	// Google 的 zh-Hant 代碼是 zh-TW
	if to == "zh-Hant" {
		to = "zh-TW"
	}
	q := url.QueryEscape(text)
	u := fmt.Sprintf("https://translate.googleapis.com/translate_a/single?client=gtx&sl=%s&tl=%s&dt=t&q=%s",
		url.QueryEscape(from), url.QueryEscape(to), q)

	var result string
	var detectedLang string
	err := googleRetry(ctx, func() error {
		cmd := exec.CommandContext(ctx, "curl.exe",
			"-s", "-S", "-f", "--max-time", "15",
			"-H", "User-Agent: Mozilla/5.0",
			u,
		)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		out, err := cmd.CombinedOutput()
		if err != nil {
			// -f：4xx/5xx 時 curl 回非零，stderr 印 "The requested URL returned error: NNN"
			if code := curlHTTPCode(string(out)); code != "" {
				return fmt.Errorf("Google 請求被拒（%s）：可能被限流或 IP 遭到封鎖，稍後再試", code)
			}
			return fmt.Errorf("curl: %w", err)
		}
		var raw []any
		if err := json.Unmarshal(out, &raw); err != nil {
			snip := strings.TrimSpace(string(out))
			if len(snip) > 120 {
				snip = snip[:120] + "…"
			}
			// 回 200 卻不是 JSON（罕見，可能是代理改寫回應）：同樣視為暫時性重試
			return fmt.Errorf("Google 回應非 JSON（%s）", snip)
		}
		if len(raw) == 0 {
			return fmt.Errorf("Google 回應為空")
		}
		// 偵測語言：raw[2] 是語言代碼（當 sl=auto 時）
		if len(raw) > 2 {
			if lang, ok := raw[2].(string); ok && lang != "" {
				detectedLang = lang
			}
		}
		segments, _ := raw[0].([]any)
		var b strings.Builder
		for _, seg := range segments {
			parts, _ := seg.([]any)
			if len(parts) > 0 {
				if s, ok := parts[0].(string); ok {
					b.WriteString(s)
				}
			}
		}
		r := strings.TrimSpace(b.String())
		if r == "" {
			return fmt.Errorf("Google 翻譯結果為空")
		}
		result = r
		return nil
	})
	if err != nil {
		return "", "", err
	}
	return result, detectedLang, nil
}

// --- 彩雲 -----------------------------------------------------------------

const caiyunToken = "token:qgemv4jr1y38jyq6vhvi"

var (
	caiyunMu      sync.Mutex
	caiyunJWT     string
	caiyunBrowser string
)

func caiyunInit(ctx context.Context) error {
	caiyunMu.Lock()
	defer caiyunMu.Unlock()
	if caiyunJWT != "" && caiyunBrowser != "" {
		return nil
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	browser := hex.EncodeToString(b)
	headers := map[string]string{
		"User-Agent":      browserUA,
		"Referer":         "https://fanyi.caiyunapp.com",
		"Origin":          "https://fanyi.caiyunapp.com",
		"Content-Type":    "application/json",
		"app-name":        "xiaoyi",
		"device-id":       browser,
		"os-type":         "web",
		"os-version":      "",
		"version":         "4.6.0",
		"Authorization":   "bearer",
		"X-Authorization": caiyunToken,
	}
	payload, _ := json.Marshal(map[string]string{"browser_id": browser})
	data, err := httpPost(ctx, "https://api.interpreter.caiyunai.com/v1/user/jwt/generate", headers, string(payload))
	if err != nil {
		return err
	}
	var result struct {
		JWT string `json:"jwt"`
	}
	if err := json.Unmarshal(data, &result); err != nil || result.JWT == "" {
		return fmt.Errorf("彩雲 JWT 取得失敗")
	}
	caiyunJWT = result.JWT
	caiyunBrowser = browser
	return nil
}

// caiyunDecrypt 解碼彩雲的 ROT 密文回應（字母旋轉 + base64）。
func caiyunDecrypt(cipherText string) (string, error) {
	const normal = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789=.+-_/"
	const cipher = "NOPQRSTUVWXYZABCDEFGHIJKLMnopqrstuvwxyzabcdefghijklm0123456789=.+-_/"
	var b strings.Builder
	for _, r := range cipherText {
		if idx := strings.IndexRune(cipher, r); idx >= 0 {
			b.WriteByte(normal[idx])
		} else {
			b.WriteRune(r)
		}
	}
	decoded, err := base64.StdEncoding.DecodeString(b.String())
	if err != nil {
		return "", err
	}
	return string(decoded), nil
}

// CaiyunTranslate 將單行文字送彩雲免費端點翻譯。
// 注意：彩雲的 trans_type 不支援 "auto"，必須是具體來源碼（如 en、zh、ja）。
// 因此當 from 為 "" 或 "auto" 時，先用 Detect() 判出來源語言再組 trans_type。
func CaiyunTranslate(ctx context.Context, from, to, text string) (string, error) {
	if err := caiyunInit(ctx); err != nil {
		return "", err
	}
	caiyunMu.Lock()
	browser, jwt := caiyunBrowser, caiyunJWT
	caiyunMu.Unlock()
	headers := map[string]string{
		"User-Agent":      browserUA,
		"Referer":         "https://fanyi.caiyunapp.com",
		"Origin":          "https://fanyi.caiyunapp.com",
		"Content-Type":    "application/json",
		"app-name":        "xiaoyi",
		"device-id":       browser,
		"os-type":         "web",
		"os-version":      "",
		"version":         "4.6.0",
		"Authorization":   "bearer",
		"X-Authorization": caiyunToken,
		"T-Authorization": jwt,
	}
	// 彩雲 trans_type 要具體來源碼：auto 時先偵測
	src := from
	if src == "" || src == "auto" {
		src = Detect(text)
		if src == "" {
			src = "en" // 偵測不出時預設英文（彩雲支援的來源碼）
		}
		// 去掉地區後綴（zh-Hant -> zh）
		src = normalizeLang(src)
	}
	tgt := to
	if tgt == "zh-Hant" || tgt == "zh-TW" {
		tgt = "zh-Hant"
	}
	payload, _ := json.Marshal(map[string]any{
		"browser_id": browser,
		"source":     []string{text},
		"trans_type": fmt.Sprintf("%s2%s", src, tgt),
		"dict":       "true",
		"cached":     "true",
		"replaced":   "true",
		"media":      "text",
		"os_type":    "web",
		"request_id": "web_fanyi",
		"model":      "",
		"style":      "formal",
	})
	data, err := httpPost(ctx, "https://api.interpreter.caiyunai.com/v1/translator", headers, string(payload))
	if err != nil {
		return "", err
	}
	var result struct {
		Target []string `json:"target"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return "", fmt.Errorf("彩雲回應解析失敗: %w", err)
	}
	if len(result.Target) == 0 {
		return "", fmt.Errorf("彩雲回應為空")
	}
	t, err := caiyunDecrypt(result.Target[0])
	if err != nil {
		return "", fmt.Errorf("彩雲解碼失敗: %w", err)
	}
	t = strings.TrimSpace(t)
	if t == "" {
		return "", fmt.Errorf("彩雲翻譯結果為空")
	}
	return t, nil
}

// --- 微軟 Translator（BYOK）-------------------------------------------

// MicrosoftTranslate 將單行文字送微軟官方 API 翻譯。
func MicrosoftTranslate(ctx context.Context, from, to, text string, cfg MicrosoftConfig) (string, error) {
	if !cfg.IsValid() {
		return "", fmt.Errorf("微軟 Translator 未設定憑證")
	}
	if from == "" || from == "auto" {
		from = "auto"
	}
	if to == "zh-Hant" {
		to = "zh-Hant"
	}
	headers := map[string]string{
		"Ocp-Apim-Subscription-Key":    cfg.Key,
		"Ocp-Apim-Subscription-Region": cfg.Region,
		"Content-Type":                 "application/json",
	}
	endpoint := strings.TrimSuffix(cfg.Endpoint, "/") + "/translate?api-version=3.0"
	u, _ := url.Parse(endpoint)
	q := u.Query()
	q.Add("from", from)
	q.Add("to", to)
	u.RawQuery = q.Encode()

	body, _ := json.Marshal([]map[string]string{{"Text": text}})
	data, err := httpPost(ctx, u.String(), headers, string(body))
	if err != nil {
		return "", err
	}
	var result []map[string]interface{}
	if err := json.Unmarshal(data, &result); err != nil {
		return "", fmt.Errorf("微軟回應解析失敗: %w", err)
	}
	if len(result) == 0 {
		return "", fmt.Errorf("微軟回應為空")
	}
	translations, _ := result[0]["translations"].([]interface{})
	if len(translations) == 0 {
		return "", fmt.Errorf("微軟翻譯為空")
	}
	transMap, _ := translations[0].(map[string]interface{})
	t, _ := transMap["text"].(string)
	t = strings.TrimSpace(t)
	if t == "" {
		return "", fmt.Errorf("微軟翻譯結果為空")
	}
	return t, nil
}

// --- DeepL（BYOK）------------------------------------------------------

// DeepLTranslate 將單行文字送 DeepL 官方 API 翻譯。
func DeepLTranslate(ctx context.Context, from, to, text string, cfg DeepLConfig) (string, error) {
	if !cfg.IsValid() {
		return "", fmt.Errorf("DeepL 未設定憑證")
	}
	if from == "" || from == "auto" {
		from = "auto"
	}
	// DeepL 的中文代碼是 ZH
	if to == "zh-Hant" || to == "zh-TW" {
		to = "ZH"
	}
	headers := map[string]string{
		"Authorization": "DeepL-Auth-Key " + cfg.Key,
		"Content-Type":  "application/json",
	}
	body, _ := json.Marshal(map[string]interface{}{
		"text":        []string{text},
		"source_lang": from,
		"target_lang": to,
	})
	data, err := httpPost(ctx, cfg.GetEndpoint(), headers, string(body))
	if err != nil {
		return "", err
	}
	var result struct {
		Translations []struct {
			Text string `json:"text"`
		} `json:"translations"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return "", fmt.Errorf("DeepL 回應解析失敗: %w", err)
	}
	if len(result.Translations) == 0 {
		return "", fmt.Errorf("DeepL 回應為空")
	}
	t := strings.TrimSpace(result.Translations[0].Text)
	if t == "" {
		return "", fmt.Errorf("DeepL 翻譯結果為空")
	}
	return t, nil
}

// --- 金山詞霸（免費端點）---------------------------------------------

// KingsoftTranslate 把單行文字送金山詞霸（iciba）翻譯。
// 端點：https://iciba.com/ifanyi/，免 key 但需 sign 簽名（動態逆向）。
// 目前 sign 演算法尚未逆向，此端點暫標「未啟用」，回明確錯誤；
// 免費引擎以 Google + 彩雲為主。
func KingsoftTranslate(ctx context.Context, from, to, text string) (string, error) {
	return "", fmt.Errorf("金山端點需 sign 簽名（未逆向，暫未啟用）；請改用 Google 或彩雲")
}

// --- 語言代碼映射 ----------------------------------------------------------

// targetLang 依服務映射目標語言代碼。
func targetLang(service, target string) string {
	switch service {
	case "google":
		if target == "zh-Hant" || target == "zh-TW" {
			return "zh-TW"
		}
	case "caiyun":
		if target == "zh-Hant" || target == "zh-TW" {
			return "zh-Hant"
		}
	case "microsoft":
		if target == "zh-Hant" || target == "zh-TW" {
			return "zh-Hant"
		}
	case "deepl":
		if target == "zh-Hant" || target == "zh-TW" {
			return "ZH"
		}
	}
	return target
}

// normalizeSource 去掉來源語言的地區後綴。
func normalizeSource(lang string) string {
	if lang == "" || lang == "auto" {
		return "auto"
	}
	return strings.SplitN(lang, "-", 2)[0]
}

// NormalizeLang 去掉語言代碼的地區後綴（en-US -> en, zh-Hant -> zh）。
func NormalizeLang(lang string) string {
	parts := strings.SplitN(lang, "-", 2)
	if len(parts) == 2 {
		return parts[0]
	}
	return lang
}

// normalizeLang 是內部小寫版本（彩雲用的就是它，去後綴即可）。
func normalizeLang(lang string) string {
	return NormalizeLang(lang)
}

// GetDeepLConfigFromEnv 從環境變數讀 DeepL 設定。
func GetDeepLConfigFromEnv() (key, endpoint string) {
	return os.Getenv("DEEPL_KEY"), os.Getenv("DEEPL_ENDPOINT")
}

// logService 記錄服務執行結果。
func logService(service, from, to string, ok bool, err error) {
	if ok {
		log.Printf("[translate/%s] %s->%s 成功", service, from, to)
	} else {
		log.Printf("[translate/%s] %s->%s 失敗: %v", service, from, to, err)
	}
}
