// 金山詞霸（iciba）內建端點，免 key。
// 端點與簽名常數來源：STranslate 開源內建插件（dictionary.iciba.com/dictionary/fy/batch）。
package translate

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	icibaBatchPath = "/dictionary/fy/batch"
	icibaBatchURL  = "https://dictionary.iciba.com" + icibaBatchPath
	icibaClient    = "6"
	icibaKey       = "1000006"
	icibaSignSalt  = "7ece94d9f9c202b0d2ec557dg4r9bc"
)

// KingsoftTranslate 把單行文字送金山詞霸內建端點翻譯（免 key）。
// 端點：https://dictionary.iciba.com/dictionary/fy/batch，MD5 簽名（client/key/salt 內建）。
// 金山詞霸沒有「自動偵測」引擎：from=auto 時 iciba 伺服器內部會借道 Google 做
// 偵測+翻譯，回傳「金山词霸已启用。金山 使用 Google。」這類 banner 當翻文。
// 因此 auto 時先以本地 Detect()（純離線）判出具體語言碼再送 iciba，讓它走自己的
// 機器翻譯、不碰 Google 路由；若仍回 banner 就報錯，不把 banner 當翻譯結果。
func KingsoftTranslate(ctx context.Context, from, to, text string) (string, error) {
	tgt := icibaLang(to)
	isAuto := from == "" || from == "auto"
	// 金山詞霸沒有「自動偵測」引擎：from=auto 時 iciba 伺服器內部借道 Google，
	// 會回傳「金山词霸已启用。金山 使用 Google。」這類 banner 當翻文。
	// 因此絕不把 auto 送給 iciba：auto 時先以本地 Detect()（純離線）判明確定語碼，
	// 判不出（純數字／符號）就預設 en，避免觸發 iciba 的 Google 路由。
	var srcCode string
	if !isAuto {
		srcCode = icibaSourceCode(from)
	} else {
		srcCode = icibaSourceCode(Detect(text))
		if srcCode == "" {
			srcCode = "en"
		}
	}

	out, err := icibaPost(ctx, srcCode, tgt, text)
	if err != nil {
		return "", err
	}
	if icibaIsBanner(out) {
		return "", fmt.Errorf("金山詞霸回傳狀態提示（%s），非翻譯結果", icibaBannerSnippet(out))
	}
	return out, nil
}

// icibaPost 送一次金山 batch 翻譯，回傳拼好的翻譯文字（可能含 banner 字樣）。
func icibaPost(ctx context.Context, srcCode, tgt, text string) (string, error) {
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	sig := icibaSignature(map[string]string{
		"client": icibaClient, "key": icibaKey, "timestamp": timestamp,
	})
	q := fmt.Sprintf("client=%s&key=%s&timestamp=%s&signature=%s", icibaClient, icibaKey, timestamp, sig)
	headers := map[string]string{
		"User-Agent":   browserUA,
		"Origin":       "https://www.iciba.com",
		"Referer":      "https://www.iciba.com/",
		"Content-Type": "application/json",
	}
	payload, _ := json.Marshal(map[string]any{
		"from":     srcCode,
		"to":       tgt,
		"textList": []string{text},
	})
	data, err := httpPost(ctx, icibaBatchURL+"?"+q, headers, string(payload))
	if err != nil {
		return "", fmt.Errorf("金山詞霸請求失敗: %w", err)
	}
	var res struct {
		Code any             `json:"code"`
		Data []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		snip := string(data)
		if len(snip) > 120 {
			snip = snip[:120] + "…"
		}
		return "", fmt.Errorf("金山詞霸回應解析失敗: %s", snip)
	}
	if !icibaSuccessCode(res.Code) {
		return "", fmt.Errorf("金山詞霸回傳非成功狀態 code=%v", res.Code)
	}
	var out []string
	for _, item := range res.Data {
		var s string
		if json.Unmarshal(item, &s) == nil {
			if s != "" {
				out = append(out, s)
			}
			continue
		}
		var o struct {
			Out string `json:"out"`
		}
		if json.Unmarshal(item, &o) == nil && o.Out != "" {
			out = append(out, o.Out)
		}
	}
	if len(out) == 0 {
		return "", fmt.Errorf("金山詞霸回應為空")
	}
	return strings.Join(out, "\n"), nil
}

// icibaIsBanner 判斷回應是否為 Google 路由的狀態提示（非翻譯）。
func icibaIsBanner(out string) bool {
	return strings.Contains(out, "金山词霸") ||
		strings.Contains(out, "金山詞霸") ||
		strings.Contains(out, "使用 Google") ||
		strings.Contains(out, "金山 使用")
}

// icibaBannerSnippet 取 banner 的前幾字供錯誤訊息顯示。
func icibaBannerSnippet(out string) string {
	s := strings.TrimSpace(out)
	if len(s) > 40 {
		return s[:40] + "…"
	}
	return s
}

// icibaLang 依 iciba 端點映射目標語言代碼：繁中用 "cht"。
func icibaLang(lang string) string {
	switch lang {
	case "zh-Hant", "zh-TW":
		return "cht"
	default:
		return normalizeLang(lang)
	}
}

// icibaSourceCode 來源語言代碼：簡/繁中都送 "zh"（iciba 來源不接受 "cht"），其餘去地區後綴。
func icibaSourceCode(lang string) string {
	switch normalizeLang(lang) {
	case "zh", "zh-Hant", "zh-TW", "zh-CN", "zh-Hans":
		return "zh"
	default:
		return normalizeLang(lang)
	}
}

// icibaSignature：參數值依 key 字元序排列拼接（不含 signature），
// 前後夾 path 與 salt，MD5 小寫 hex。
func icibaSignature(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(icibaBatchPath)
	for _, k := range keys {
		b.WriteString(params[k])
	}
	b.WriteString(icibaSignSalt)
	sum := md5.Sum([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func icibaSuccessCode(code any) bool {
	switch v := code.(type) {
	case float64:
		return v == 1
	case string:
		return v == "1"
	}
	return false
}

// =====================================================================
// 單詞卡片（截圖樣式：音標 + 詞性釋義 + 變位 + 縮寫）
// =====================================================================

// WordPart 是一組詞性釋義（part="v."/"n."…，means=釋義清單）。
type WordPart struct {
	Part  string   `json:"part"`
	Means []string `json:"means"`
}

// WordCard 是金山詞霸單詞卡片資料。Found=false 代表查無詞條（前端回退一般翻譯）。
// 空欄位為 ""（前端不顯示）。
type WordCard struct {
	Found    bool       `json:"found"`
	Word     string     `json:"word"`
	PhUK     string     `json:"ph_uk"`
	PhUS     string     `json:"ph_us"`
	PhUKURL  string     `json:"ph_uk_url"`
	PhUSURL  string     `json:"ph_us_url"`
	Parts    []WordPart `json:"parts"`
	Plural   string     `json:"plural"`
	Past     string     `json:"past"`
	PastPart string     `json:"past_part"`
	Ing      string     `json:"ing"`
	Third    string     `json:"third"`
	Abbrs    []WordPart `json:"abbrs"`
}

// IsWord 判定 input 是否「單詞」（純字母＋連字，長 1~30），決定要不要走卡片。
func IsWord(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 30 {
		return false
	}
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '-' || r == '\'') {
			return false
		}
	}
	return true
}

// KingsoftWordCard 抓金山詞霸單詞卡片（word 頁 __NEXT_DATA__）。
// 單詞查無卡片時 Found=false（前端回退一般翻譯）。
func KingsoftWordCard(ctx context.Context, word string) (WordCard, error) {
	u := "https://www.iciba.com/word?w=" + url.QueryEscape(strings.ToLower(strings.TrimSpace(word)))
	html, err := httpGet(ctx, u, map[string]string{
		"User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/127.0.0.0 Safari/537.36",
		"Referer":    "https://www.iciba.com/",
	})
	if err != nil {
		return WordCard{}, fmt.Errorf("金山詞霸單詞頁抓取失敗: %w", err)
	}
	jstr, err := extractNextData(string(html))
	if err != nil {
		return WordCard{}, err
	}
	var d struct {
		Props struct {
			PageProps struct {
				InitialReduxState struct {
					Word struct {
						WordInfo json.RawMessage `json:"wordInfo"`
					} `json:"word"`
				} `json:"initialReduxState"`
			} `json:"pageProps"`
		} `json:"props"`
	}
	if err := json.Unmarshal([]byte(jstr), &d); err != nil {
		return WordCard{}, fmt.Errorf("金山詞霸單詞頁 JSON 解析失敗: %w", err)
	}
	wi := d.Props.PageProps.InitialReduxState.Word.WordInfo
	if len(wi) == 0 {
		return WordCard{}, nil // 無詞條，回退
	}
	var info struct {
		BaesInfo struct {
			WordName string `json:"word_name"`
			Exchange struct {
				WordPl    []string `json:"word_pl"`
				WordThird []string `json:"word_third"`
				WordPast  []string `json:"word_past"`
				WordDone  []string `json:"word_done"`
				WordIng   []string `json:"word_ing"`
			} `json:"exchange"`
			Symbols []struct {
				PhEn    string     `json:"ph_en"`
				PhAm    string     `json:"ph_am"`
				PhEnMp3 string     `json:"ph_en_mp3"`
				PhAmMp3 string     `json:"ph_am_mp3"`
				Parts   []WordPart `json:"parts"`
			} `json:"symbols"`
			BaesElse []struct {
				WordName string   `json:"word_name"`
				Symbols  []struct {
					Parts []WordPart `json:"parts"`
				} `json:"symbols"`
			} `json:"baesElse"`
		} `json:"baesInfo"`
	}
	if err := json.Unmarshal(wi, &info); err != nil {
		return WordCard{}, fmt.Errorf("金山詞霸 wordInfo 解析失敗: %w", err)
	}
	bi := info.BaesInfo
	card := WordCard{Word: strings.TrimSpace(bi.WordName)}
	// iciba 查無單詞時會重定向到預設頁（回不相干的詞條）：詞名跟輸入對不上就丟棄，
	// 前端回退一般翻譯（照 STranslate 的校驗）。
	input := strings.ToLower(strings.TrimSpace(word))
	if !strings.EqualFold(card.Word, input) {
		return WordCard{}, nil
	}
	card.Plural, card.Past, card.PastPart, card.Ing, card.Third =
		firstNonEmpty(bi.Exchange.WordPl), firstNonEmpty(bi.Exchange.WordPast),
		firstNonEmpty(bi.Exchange.WordDone), firstNonEmpty(bi.Exchange.WordIng),
		firstNonEmpty(bi.Exchange.WordThird)
	for _, s := range bi.Symbols {
		for _, p := range s.Parts {
			card.Parts = append(card.Parts, p)
		}
		if card.PhUK == "" {
			card.PhUK = strings.TrimSpace(s.PhEn)
			card.PhUKURL = s.PhEnMp3
		}
		if card.PhUS == "" {
			card.PhUS = strings.TrimSpace(s.PhAm)
			card.PhUSURL = s.PhAmMp3
		}
	}
	for _, be := range bi.BaesElse {
		for _, s := range be.Symbols {
			for _, p := range s.Parts {
				card.Abbrs = append(card.Abbrs, WordPart{Part: p.Part + " " + be.WordName, Means: p.Means})
			}
		}
	}
	// 介面為繁中：釋義簡轉繁
	for i := range card.Parts {
		for j := range card.Parts[i].Means {
			card.Parts[i].Means[j] = SimplifiedToTraditional(card.Parts[i].Means[j])
		}
	}
	for i := range card.Abbrs {
		for j := range card.Abbrs[i].Means {
			card.Abbrs[i].Means[j] = SimplifiedToTraditional(card.Abbrs[i].Means[j])
		}
	}
	if len(card.Parts) == 0 && len(card.Abbrs) == 0 && card.Plural == "" && card.Past == "" {
		return card, nil // 無有效內容，Found 保持 false，前端回退
	}
	card.Found = true
	return card, nil
}

const nextDataTag = `<script id="__NEXT_DATA__" type="application/json">`

// extractNextData 抓 word 頁第一支 __NEXT_DATA__ 內的 JSON。
// Go RE2 沒有 lazy 量化（.*?），用 strings.Index 精確定位，
// 避免吃到頁面後續的其他 </script>。
func extractNextData(html string) (string, error) {
	start := strings.Index(html, nextDataTag)
	if start < 0 {
		return "", fmt.Errorf("金山詞霸單詞頁沒有 __NEXT_DATA__（可能封鎖或改版）")
	}
	start += len(nextDataTag)
	end := strings.Index(html[start:], "</script>")
	if end < 0 {
		return "", fmt.Errorf("金山詞霸單詞頁 __NEXT_DATA__ 未闭合")
	}
	return html[start : start+end], nil
}

func firstNonEmpty(xs []string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}
