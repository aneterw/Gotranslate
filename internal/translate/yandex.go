// Yandex 翻译内建端点（免 key）。
// 端点与 ucid 做法来源：STranslate 开源内建插件（translate.yandex.net/api/v1/tr.json）。
package translate

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
)

const yandexURL = "https://translate.yandex.net/api/v1/tr.json/translate"

var (
	yandexMu      sync.Mutex
	yandexUcid    [16]byte
	yandexUcidExp time.Time
)

// YandexTranslate 把单行文字送 Yandex 内建端点翻译（免 key）。
// lang 格式 "src-tgt"；src 为 auto/空时只传 tgt。
func YandexTranslate(ctx context.Context, from, to, text string) (string, error) {
	ucid := nextYandexUcid()
	form := url.Values{}
	form.Set("text", text)
	form.Set("lang", yandexLangPair(from, to))
	form.Set("ucid", ucid)
	form.Set("srv", "android")
	form.Set("format", "text")

	headers := map[string]string{
		"User-Agent": "ru.yandex.translate/3.20.2024",
		"Content-Type": "application/x-www-form-urlencoded",
	}
	data, err := httpPost(ctx, yandexURL, headers, form.Encode())
	if err != nil {
		return "", fmt.Errorf("Yandex 请求失败: %w", err)
	}
	var res struct {
		Text []string `json:"text"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		sn := string(data)
		if len(sn) > 120 {
			sn = sn[:120] + "…"
		}
		return "", fmt.Errorf("Yandex 回应解析失败: %s", sn)
	}
	if len(res.Text) == 0 || strings.TrimSpace(res.Text[0]) == "" {
		return "", fmt.Errorf("Yandex 翻译结果为空")
	}
	return strings.TrimSpace(res.Text[0]), nil
}

// nextYandexUcid：随机 ucid（GUID 去横线大写），6 分钟内复用，过期换新。
func nextYandexUcid() string {
	yandexMu.Lock()
	defer yandexMu.Unlock()
	if time.Now().After(yandexUcidExp) {
		_, _ = rand.Read(yandexUcid[:])
		yandexUcidExp = time.Now().Add(6 * time.Minute)
	}
	return strings.ToUpper(strings.ReplaceAll(fmt.Sprintf("%X", yandexUcid), "-", ""))
}

// yandexLangPair：来源 auto/空时只传目标；否则 "src-tgt"。
func yandexLangPair(from, to string) string {
	f := normalizeLang(from)
	t := normalizeLang(to)
	if f == "auto" || f == "" {
		if t == "zh-Hant" || t == "zh-TW" {
			return "zh"
		}
		return t
	}
	if t == "zh-Hant" || t == "zh-TW" {
		t = "zh"
	}
	return f + "-" + t
}
