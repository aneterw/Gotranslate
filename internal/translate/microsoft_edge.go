// 微软翻译内建端点（免 key），两条路互备：
//  1. Edge token：GET edge.microsoft.com/translate/auth 换 Bearer token（缓存至过期前 1 分钟）
//  2. legacy HMAC：X-MT-Signature 固定私钥签名（MSTranslatorAndroidApp 协议）
// 端点与签名来源：STranslate 开源内建插件。
package translate

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	msLegacyHost   = "api.cognitive.microsofttranslator.com"
	msEdgeHost     = "api-edge.cognitive.microsofttranslator.com"
	msEdgeAuthURL  = "https://edge.microsoft.com/translate/auth"
	msAPIVersion   = "3.0"
	msTokenFallback = 5 * time.Minute
	msTokenSkew     = 1 * time.Minute
)

// MSTranslatorAndroidApp 协议固定私钥（STranslate 内建插件公开值）。
var msPrivateKey = []byte{
	0xa2, 0x29, 0x3a, 0x3d, 0xd0, 0xdd, 0x32, 0x73,
	0x97, 0x7a, 0x64, 0xdb, 0xc2, 0xf3, 0x27, 0xf5,
	0xd7, 0xbf, 0x87, 0xd9, 0x45, 0x9d, 0xf0, 0x5a,
	0x09, 0x66, 0xc6, 0x30, 0xc6, 0x6a, 0xaa, 0x84,
	0x9a, 0x41, 0xaa, 0x94, 0x3a, 0xa8, 0xd5, 0x1a,
	0x6e, 0x4d, 0xaa, 0xc9, 0xa3, 0x70, 0x12, 0x35,
	0xc7, 0xeb, 0x12, 0xf6, 0xe8, 0x23, 0x07, 0x9e,
	0x47, 0x10, 0x95, 0x91, 0x88, 0x55, 0xd8, 0x17,
}

var (
	msEdgeMu    sync.Mutex
	msEdgeToken string
	msEdgeExpAt time.Time
)

// MicrosoftEdgeTranslate 把单行文字送微软内建端点翻译（免 key）。
// 先试 Edge 装置 token 路，失败回 legacy HMAC 签名路。
// legacy 路关键：dateTime 必须逐字节对齐 C# 原版（见 msDateTimeNow 注释）。
func MicrosoftEdgeTranslate(ctx context.Context, from, to, text string) (string, error) {
	if out, err := msEdgeTranslate(ctx, from, to, text); err == nil {
		return out, nil
	}
	out, err := msLegacyTranslate(ctx, from, to, text)
	if err != nil {
		return "", fmt.Errorf("微软内建请求失败: %w", err)
	}
	return out, nil
}

// msTranslatePath：组 "host/translate?api-version=3.0&to=XX[&from=YY]"（不含协议）。
func msTranslatePath(host, from, to string) string {
	tgt := msLang(to)
	path := fmt.Sprintf("%s/translate?api-version=%s&to=%s", host, msAPIVersion, tgt)
	src := msLang(from)
	if src != "" && src != "auto" {
		path += "&from=" + src
	}
	return path
}

// msLang：繁中 → "zh-Hant"，简中 → "zh-Hans"，auto 保留，其余去地区后缀。
func msLang(lang string) string {
	switch lang {
	case "zh-Hant", "zh-TW":
		return "zh-Hant"
	case "zh-Hans":
		return "zh-Hans"
	default:
		return normalizeLang(lang)
	}
}

func msEdgeTranslate(ctx context.Context, from, to, text string) (string, error) {
	token, err := getMsEdgeToken(ctx)
	if err != nil {
		return "", err
	}
	path := msTranslatePath(msEdgeHost, from, to)
	headers := map[string]string{
		"Authorization": "Bearer " + token,
		"Content-Type":  "application/json",
	}
	return msPostParse(ctx, "https://"+path, headers, text)
}

func msLegacyTranslate(ctx context.Context, from, to, text string) (string, error) {
	path := msTranslatePath(msLegacyHost, from, to)
	guid := msNewGUID()
	dateTime := msDateTimeNow()
	sig := msSignature(path, dateTime, guid)
	headers := map[string]string{
		"User-Agent":     browserUA,
		"Content-Type":   "application/json",
		"X-MT-Signature": sig,
	}
	return msPostParse(ctx, "https://"+path, headers, text)
}

// msPostParse：POST [{"Text":...}] 并解析 arr[0].translations[0].text。
func msPostParse(ctx context.Context, urlStr string, headers map[string]string, text string) (string, error) {
	body, _ := json.Marshal([]map[string]string{{"Text": text}})
	data, err := httpPost(ctx, urlStr, headers, string(body))
	if err != nil {
		return "", fmt.Errorf("微软内建请求失败: %w", err)
	}
	var arr []struct {
		Translations []struct {
			Text string `json:"text"`
		} `json:"translations"`
	}
	if err := json.Unmarshal(data, &arr); err != nil {
		sn := string(data)
		if len(sn) > 120 {
			sn = sn[:120] + "…"
		}
		return "", fmt.Errorf("微软内建回应解析失败: %s", sn)
	}
	if len(arr) == 0 || len(arr[0].Translations) == 0 || strings.TrimSpace(arr[0].Translations[0].Text) == "" {
		return "", fmt.Errorf("微软内建翻译结果为空")
	}
	return strings.TrimSpace(arr[0].Translations[0].Text), nil
}

// getMsEdgeToken：取 Edge 装置 token（缓存，过期前 1 分钟刷新；无法解析 exp 时按 5 分钟寿命）。
func getMsEdgeToken(ctx context.Context) (string, error) {
	msEdgeMu.Lock()
	defer msEdgeMu.Unlock()
	if msEdgeToken != "" && time.Now().Before(msEdgeExpAt.Add(-msTokenSkew)) {
		return msEdgeToken, nil
	}
	data, err := httpGet(ctx, msEdgeAuthURL, map[string]string{"User-Agent": browserUA})
	if err != nil {
		return "", fmt.Errorf("取 Edge token 失败: %w", err)
	}
	token := strings.Trim(strings.TrimSpace(string(data)), "\"")
	if token == "" {
		return "", fmt.Errorf("Edge token 为空")
	}
	msEdgeToken = token
	if exp, ok := msJwtExp(token); ok {
		msEdgeExpAt = exp
	} else {
		msEdgeExpAt = time.Now().Add(msTokenFallback)
	}
	return token, nil
}

// msJwtExp：解 JWT payload 的 exp（Unix 秒）；解不出回 ok=false。
func msJwtExp(token string) (time.Time, bool) {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return time.Time{}, false
	}
	payload := strings.NewReplacer("-", "+", "_", "/").Replace(parts[1])
	if pad := 4 - len(payload)%4; pad < 4 {
		payload += strings.Repeat("=", pad)
	}
	b, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return time.Time{}, false
	}
	var j struct {
		Exp int64 `json:"exp"`
	}
	if err := json.Unmarshal(b, &j); err != nil || j.Exp <= 0 {
		return time.Time{}, false
	}
	return time.Unix(j.Exp, 0), true
}

// msNewGUID：32 位小写 hex（等价 C# Guid.NewGuid().ToString("N")）。
func msNewGUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// rand 失败极罕见；退回时间种子
		sum := sha256.Sum256([]byte(fmt.Sprintf("%d", time.Now().UnixNano())))
		copy(b[:], sum[:16])
	}
	return hex.EncodeToString(b[:])
}

// msDateTimeNow：照 C# 原版（UtcNow + invariant 文化）：
//   DateTimeOffset.UtcNow.ToString("ddd, dd MMM yyyy HH:mm:ssG\MT", InvariantCulture)
// .NET 自訂格式中 G、\M、T 全為「字面字元」→ 尾端恒為 "GMT"（非時區偏移、也非 "GMTMT"）。
// 已用 PowerShell byte dump 驗證：C# 實例輸出 "Thu, 17 Dec 2026 03:05:54GMT"（len=28）。
func msDateTimeNow() string {
	now := time.Now().UTC()
	return fmt.Sprintf("%s, %02d %s %d %02d:%02d:%02dGMT",
		now.Weekday().String()[:3], now.Day(), now.Month().String()[:3], now.Year(),
		now.Hour(), now.Minute(), now.Second())
}

// msSignature：MSTranslatorAndroidApp::{hmac}::{dateTime}::{guid}，
// hmac = HMAC-SHA256(lower("MSTranslatorAndroidApp"+escapedPath+dateTime+guid), 私钥)。
func msSignature(requestPath, dateTime, guid string) string {
	plain := strings.ToLower(fmt.Sprintf("MSTranslatorAndroidApp%s%s%s",
		msEscapeDataString(requestPath), dateTime, guid))
	mac := hmac.New(sha256.New, msPrivateKey)
	mac.Write([]byte(plain))
	return fmt.Sprintf("MSTranslatorAndroidApp::%s::%s::%s",
		base64.StdEncoding.EncodeToString(mac.Sum(nil)), dateTime, guid)
}

// msEscapeDataString：等价 C# Uri.EscapeDataString（unreserved 字符不转码）。
func msEscapeDataString(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
