// Package tts 提供雙引擎朗讀：
//   - Edge TTS：微軟 Edge 免費串流語音（需網路，mp3 分段預取）
//   - SAPI：Windows 系統音（本地 Natural/Online 語音，零延遲）
//
// 重寫自 YTGo 的 tts 套件。
package tts

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gorilla/websocket"
)

const (
	wssBaseURL   = "wss://speech.platform.bing.com/consumer/speech/synthesize/readaloud/edge/v1"
	gecVersion   = "2-143.0.3650.75"
	originExt    = "chrome-extension://jdiccldimpdaibmpdkjnbmckianbfold"
	userAgent    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36 Edg/143.0.0.0"
	audioFormat  = "audio-24khz-48kbitrate-mono-mp3"
	configJSON   = `{"context":{"synthesis":{"audio":{"metadataoptions":{"sentenceBoundaryEnabled":"true","wordBoundaryEnabled":"false"},"outputFormat":"` + audioFormat + `"}}}}`
	maxChunkBytes = 3000
)

// VoiceOption 是可選語音（設定 UI 用）。
type VoiceOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// voices 依語言代碼列出Edge 神經語音（男聲優先，沿用 YTGo 偏好）。
var voices = map[string][]string{
	"zh-Hant": {"zh-CN-YunyangNeural", "zh-TW-YunJheNeural", "zh-TW-HsiaoChenNeural", "zh-TW-HsiaoYuNeural", "zh-CN-YunxiNeural"},
	"zh-Hans": {"zh-CN-YunyangNeural", "zh-CN-YunxiNeural", "zh-TW-YunJheNeural", "zh-TW-HsiaoChenNeural"},
	"en":      {"en-US-GuyNeural", "en-US-AndrewNeural", "en-US-ChrisNeural", "en-US-EmmaNeural"},
	"ja":      {"ja-JP-KeitaNeural", "ja-JP-DaichiNeural", "ja-JP-ShokoNeural"},
}

// voiceCatalog 依語言列出可選語音。
var voiceCatalog = map[string][]VoiceOption{
	"zh-Hant": {
		{ID: "zh-CN-YunyangNeural", Label: "雲揚（男）"},
		{ID: "zh-TW-YunJheNeural", Label: "雲嘉（男·台）"},
		{ID: "zh-TW-HsiaoChenNeural", Label: "曉萱（女·台）"},
		{ID: "zh-TW-HsiaoYuNeural", Label: "曉铃（女·台）"},
		{ID: "zh-CN-YunxiNeural", Label: "雲希（女）"},
	},
	"zh-Hans": {
		{ID: "zh-CN-YunyangNeural", Label: "雲揚（男）"},
		{ID: "zh-CN-YunxiNeural", Label: "雲希（女）"},
	},
	"en": {
		{ID: "en-US-GuyNeural", Label: "Guy（男）"},
		{ID: "en-US-AndrewNeural", Label: "Andrew（男）"},
		{ID: "en-US-EmmaNeural", Label: "Emma（女）"},
	},
	"ja": {
		{ID: "ja-JP-KeitaNeural", Label: "圭太（男）"},
		{ID: "ja-JP-DaichiNeural", Label: "大智（男）"},
		{ID: "ja-JP-ShokoNeural", Label: "陽葵（女）"},
	},
}

// VoiceOptions 回傳指定語言的可選語音；未知語言回 zh-Hant 清單。
func VoiceOptions(lang string) []VoiceOption {
	if v, ok := voiceCatalog[lang]; ok {
		return v
	}
	return voiceCatalog["zh-Hant"]
}

// parseSpeed 把速度字串轉成倍率；空/無效用 1.15。
func parseSpeed(speed string) float64 {
	if v, err := strconv.ParseFloat(speed, 64); err == nil && v > 0 {
		if v > 2 {
			v = 2
		}
		if v < 0.5 {
			v = 0.5
		}
		return v
	}
	return 1.15
}

func uuidHex() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return hex.EncodeToString(b[:])
}

func muid() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return strings.ToUpper(hex.EncodeToString(b[:]))
}

func dateToString() string {
	return time.Now().UTC().Format("Mon Jan 02 2006 15:04:05 GMT+0000 (Coordinated Universal Time)")
}

func escapeSSML(s string) string {
	s = strings.ReplaceAll(s, "\v", " ")
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	return s
}

func extractPath(msg []byte) string {
	for _, line := range bytes.Split(msg, []byte("\r\n")) {
		if p, _, ok := bytes.Cut(line, []byte("Path:")); ok {
			return strings.TrimSpace(string(p))
		}
	}
	return ""
}

// synthesizeChunk 用 Edge TTS WebSocket 協定合成一段短文字，回傳 mp3。
func synthesizeChunk(ctx context.Context, text, voice string, rate float64) ([]byte, error) {
	pct := int(math.Round((rate - 1) * 100))
	ssml := fmt.Sprintf(
		"<speak version='1.0' xmlns='http://www.w3.org/2001/10/synthesis' xml:lang='en-US'>"+
			"<voice name='%s'><prosody pitch='+0%%' rate='%+d%%' volume='+0%%'>%s</prosody></voice></speak>",
		voice, pct, text)

	connID := uuidHex()
	gec := generateSecMSGec()
	url := fmt.Sprintf("%s?TrustedClientToken=%s&ConnectionId=%s&Sec-MS-GEC=%s&Sec-MS-GEC-Version=%s",
		wssBaseURL, trustedClientToken, connID, gec, gecVersion)

	dialer := websocket.Dialer{HandshakeTimeout: 30 * time.Second}
	hdr := http.Header{}
	hdr.Set("User-Agent", userAgent)
	hdr.Set("Accept-Encoding", "gzip, deflate, br, zstd")
	hdr.Set("Accept-Language", "en-US,en;q=0.9")
	hdr.Set("Pragma", "no-cache")
	hdr.Set("Cache-Control", "no-cache")
	hdr.Set("Origin", originExt)
	hdr.Set("Cookie", "muid="+muid()+";")

	conn, resp, err := dialer.DialContext(ctx, url, hdr)
	if err != nil {
		detail := ""
		if resp != nil {
			detail = fmt.Sprintf(" (HTTP %d)", resp.StatusCode)
		}
		return nil, fmt.Errorf("Edge TTS 連線失敗%s: %v", detail, err)
	}
	defer conn.Close()

	ts := dateToString()
	if err := conn.WriteMessage(websocket.TextMessage, []byte(
		"X-Timestamp:"+ts+"\r\n"+
			"Content-Type:application/json; charset=utf-8\r\n"+
			"Path:speech.config\r\n\r\n"+configJSON+"\r\n")); err != nil {
		return nil, fmt.Errorf("Edge TTS 設定訊息發送失敗: %w", err)
	}
	if err := conn.WriteMessage(websocket.TextMessage, []byte(
		"X-RequestId:"+uuidHex()+"\r\n"+
			"Content-Type:application/ssml+xml\r\n"+
			"X-Timestamp:"+ts+"Z\r\n"+
			"Path:ssml\r\n\r\n"+ssml)); err != nil {
		return nil, fmt.Errorf("Edge TTS SSML 發送失敗: %w", err)
	}

	var audio bytes.Buffer
	for {
		_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
		msgType, msg, err := conn.ReadMessage()
		if err != nil {
			if audio.Len() == 0 {
				return nil, fmt.Errorf("Edge TTS 連線中斷: %v", err)
			}
			break
		}
		switch msgType {
		case websocket.TextMessage:
			if extractPath(msg) == "turn.end" {
				return audio.Bytes(), nil
			}
		case websocket.BinaryMessage:
			if len(msg) < 2 {
				continue
			}
			headerLen := int(binary.BigEndian.Uint16(msg[:2]))
			if headerLen > len(msg) {
				continue
			}
			payload := msg[headerLen+2:]
			if len(payload) > 0 {
				audio.Write(payload)
			}
		}
	}
	if audio.Len() == 0 {
		return nil, fmt.Errorf("未收到語音資料")
	}
	return audio.Bytes(), nil
}

// splitForTTS 依 byte 切分 SSML 文字，避免單次超過 3000 bytes。
func splitForTTS(text string, maxBytes int) []string {
	data := []byte(text)
	if len(data) <= maxBytes {
		return []string{text}
	}
	var chunks []string
	rest := data
	for len(rest) > maxBytes {
		cut := bytes.LastIndex(rest[:maxBytes], []byte("\n"))
		if cut < 0 {
			cut = bytes.LastIndex(rest[:maxBytes], []byte(" "))
		}
		if cut < 0 {
			cut = maxBytes
		}
		for cut > 0 && !utf8.RuneStart(rest[cut]) {
			cut--
		}
		if i := bytes.LastIndexByte(rest[:cut], '&'); i >= 0 && !bytes.Contains(rest[i:cut], []byte(";")) {
			cut = i
		}
		if cut <= 0 {
			cut = maxBytes
		}
		chunk := strings.TrimSpace(string(rest[:cut]))
		if chunk != "" {
			chunks = append(chunks, chunk)
		}
		rest = rest[cut:]
	}
	if chunk := strings.TrimSpace(string(rest)); chunk != "" {
		chunks = append(chunks, chunk)
	}
	return chunks
}

// synthesizeAll 逐段合成並串接 mp3。
func synthesizeAll(ctx context.Context, text, voice string, rate float64) ([]byte, error) {
	chunks := splitForTTS(escapeSSML(text), maxChunkBytes)
	var out bytes.Buffer
	var lastErr error
	for i, chunk := range chunks {
		audio, err := synthesizeChunk(ctx, chunk, voice, rate)
		if err != nil {
			if out.Len() > 0 {
				log.Printf("Edge TTS: chunk %d/%d failed, keeping %d bytes of earlier audio: %v", i+1, len(chunks), out.Len(), err)
				return out.Bytes(), nil
			}
			lastErr = err
			break
		}
		out.Write(audio)
	}
	if out.Len() == 0 {
		if lastErr == nil {
			lastErr = fmt.Errorf("語音 %s 輸出為空", voice)
		}
		return nil, lastErr
	}
	return out.Bytes(), nil
}

// SpeechSegment 是 UI 可播放的單位：文字 + base64 mp3 + 預估時長。
type SpeechSegment struct {
	Text        string `json:"text"`
	AudioBase64 string `json:"audio_base64"`
	DurationMs  int    `json:"duration_ms"`
	Cached      bool   `json:"cached"`
}

// ttsCacheDir 是 mp3 快取目錄：%APPDATA%\GoTranslate\tts\
func ttsCacheDir() string {
	roaming := os.Getenv("APPDATA")
	if roaming == "" {
		roaming = filepath.Join(os.TempDir(), "GoTranslate")
	}
	return filepath.Join(roaming, "GoTranslate", "tts")
}

func cacheKey(voice, speed, text string) string {
	h := sha256.Sum256([]byte(voice + "|" + speed + "|" + text))
	return hex.EncodeToString(h[:])[:16]
}

func estimateDurationMs(text string, rate float64) int {
	rate = math.Max(rate, 0.5)
	cjk, other := 0, 0
	for _, r := range text {
		switch {
		case r >= 0x2E80 && r <= 0x9FFF, r >= 0xF900 && r <= 0xFAFF, r >= 0x3040 && r <= 0x30FF:
			cjk++
		case unicode.IsSpace(r):
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			other++
		}
	}
	secs := float64(cjk)*0.25 + float64(other)/14.0
	if secs <= 0 {
		secs = 0.3
	}
	return int(secs / rate * 1000)
}

// SplitForSpeech 把長文切成 UI 逐段合成的段。首段 200 字快起播，其餘 ~500 字。
func SplitForSpeech(text string) []string {
	trimmed := strings.TrimSpace(text)
	if len(trimmed) <= maxChunkBytes {
		return nil
	}
	parts := strings.Split(trimmed, "\n")
	var chunks []string
	first := true
	var cur strings.Builder
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		limit := 200
		if !first {
			limit = 500
		}
		for len(p) > limit {
			cut := lastWordBoundary(p, limit)
			chunks = append(chunks, p[:cut])
			p = strings.TrimLeft(p[cut:], " ")
			first = false
		}
		if p == "" {
			continue
		}
		if first && cur.Len() == 0 {
			cur.WriteString(p)
			if cur.Len() >= 200 {
				chunks = append(chunks, cur.String())
				cur.Reset()
				first = false
			}
			continue
		}
		if cur.Len()+len(p) > 500 && cur.Len() > 0 {
			chunks = append(chunks, cur.String())
			cur.Reset()
		}
		if cur.Len() > 0 {
			cur.WriteString(" ")
		}
		cur.WriteString(p)
	}
	if cur.Len() > 0 {
		chunks = append(chunks, cur.String())
	}
	if len(chunks) <= 1 {
		return nil
	}
	return chunks
}

func lastWordBoundary(s string, limit int) int {
	if limit >= len(s) {
		return len(s)
	}
	window := s[:limit]
	cut := strings.LastIndexAny(window, "。！？.!?\n ")
	if cut <= 0 {
		cut = limit
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
	}
	return cut
}

// SynthesizeOne 合成單段文字，帶磁碟快取。
func SynthesizeOne(ctx context.Context, text, lang, voice, speed string) (SpeechSegment, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return SpeechSegment{}, fmt.Errorf("沒有可朗讀的文字")
	}
	rate := parseSpeed(speed)
	list, ok := voices[lang]
	if !ok {
		list = voices["zh-Hant"]
	}
	if voice != "" && voice != "auto" {
		list = append([]string{voice}, list...)
	}
	key := cacheKey(voice, speed, text)
	dir := ttsCacheDir()
	path := filepath.Join(dir, key+".mp3")
	if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
		return SpeechSegment{
			Text:        text,
			AudioBase64: base64.StdEncoding.EncodeToString(data),
			DurationMs:  estimateDurationMs(text, rate),
			Cached:      true,
		}, nil
	}
	var lastErr error
	for _, v := range list {
		audio, err := synthesizeAll(ctx, text, v, rate)
		if err != nil {
			lastErr = err
			continue
		}
		_ = os.MkdirAll(dir, 0o755)
		if werr := os.WriteFile(path, audio, 0o644); werr != nil {
			log.Printf("[tts] cache write %s: %v", key, werr)
		}
		return SpeechSegment{
			Text:        text,
			AudioBase64: base64.StdEncoding.EncodeToString(audio),
			DurationMs:  estimateDurationMs(text, rate),
		}, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("沒有可用的 TTS 語音")
	}
	return SpeechSegment{}, fmt.Errorf("Edge TTS 合成失敗: %w", lastErr)
}

// Synthesize 整段合成（不分段），回傳 base64 mp3。
func Synthesize(ctx context.Context, text, lang, voice, speed string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", fmt.Errorf("沒有可朗讀的文字")
	}
	rate := parseSpeed(speed)
	list, ok := voices[lang]
	if !ok {
		list = voices["zh-Hant"]
	}
	if voice != "" && voice != "auto" {
		list = append([]string{voice}, list...)
	}
	for _, v := range list {
		audio, err := synthesizeAll(ctx, text, v, rate)
		if err != nil {
			continue
		}
		return base64.StdEncoding.EncodeToString(audio), nil
	}
	return "", fmt.Errorf("Edge TTS 合成失敗")
}

// ClearCache 清空 tts mp3 快取。
func ClearCache() error {
	dir := ttsCacheDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var firstErr error
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
