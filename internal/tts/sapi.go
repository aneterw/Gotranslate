// SAPI 5 引擎：直接發聲（系統音 + Natural 語音），零延遲。
// 重寫自 YTGo 的 tts/sapi.go，保留關鍵修正：
//   1. SAPI 專用 OS 執行緒 + 訊息泵（Online proxy 需要）
//   2. rune 切分（中文 byte 切會切到半字）
//   3. initCOM 容錯
//   4. 動態列所有 natural/online 語音 + 重試 3 次
//
// 重要紀律（勿擅動）：
//   - 所有 COM 呼叫必須走 sapiCmdCh 排到 SAPI 專用執行緒
//   - 用 PutPropertyRef 而非 PutProperty 設 Voice
//   - SapiStop 釋放 SpVoice 物件砍斷 Online 串流
package tts

import (
	"fmt"
	"log"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	"golang.org/x/sys/windows"
)

type sapiState struct {
	mu      sync.Mutex
	unknown *ole.IUnknown
	voice   *ole.IDispatch
	created bool
}

var (
	sapi         = &sapiState{}
	sapiCmdCh    = make(chan sapiCmd, 64)
	sapiThreadUp bool
)

type sapiCmd struct {
	fn   func()
	done chan error
}

// startSapiThread 啟動 SAPI 專用 dispatcher（僅一次）。
func startSapiThread() {
	if sapiThreadUp {
		return
	}
	sapiThreadUp = true
	go func() {
		runtime.LockOSThread()
		if err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED); err != nil {
			log.Printf("[tts/sapi] COM 初始化: %v", err)
		} else {
			log.Printf("[tts/sapi] 專用 SAPI 執行緒已啟動")
		}
		user32, _ := windows.LoadDLL("user32.dll")
		peekMsg, _ := user32.FindProc("PeekMessageW")
		const PM_REMOVE = 0x0001
		type msgT struct {
			Hwnd    uintptr
			Message uint32
			_       uint32
			WParam  uintptr
			LParam  uintptr
			Time    uint32
			PtX     int32
			PtY     int32
		}
		for cmd := range sapiCmdCh {
			var err error
			func() {
				defer func() {
					if r := recover(); r != nil {
						err = fmt.Errorf("SAPI 執行緒 panic: %v", r)
					}
				}()
				cmd.fn()
			}()
			cmd.done <- err
			var m msgT
			peekMsg.Call(0, uintptr(unsafe.Pointer(&m)), 0, 0, PM_REMOVE)
			time.Sleep(5 * time.Millisecond)
		}
	}()
}

func onSapiThread(f func()) error {
	startSapiThread()
	done := make(chan error, 1)
	sapiCmdCh <- sapiCmd{fn: f, done: done}
	return <-done
}

// initCOM 初始化 COM；tolerates S_FALSE（已初始化）與 Online proxy 的 RPC 錯誤。
func initCOM() error {
	err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED)
	if err != nil {
		if strings.Contains(err.Error(), "0x80010106") {
			return nil // 已初始化，正常
		}
		if strings.Contains(err.Error(), "功能錯誤") ||
			strings.Contains(err.Error(), "0x800706BA") ||
			strings.Contains(err.Error(), "0x80010107") {
			log.Printf("[tts/sapi] initCOM 非致命: %v（COM 已可用）", err)
			return nil
		}
		log.Printf("[tts/sapi] initCOM 失敗: %v", err)
		return fmt.Errorf("COM 初始化失敗: %w", err)
	}
	return nil
}

func getSpVoice() (*ole.IDispatch, error) {
	sapi.mu.Lock()
	defer sapi.mu.Unlock()
	if err := initCOM(); err != nil {
		return nil, err
	}
	if sapi.created && sapi.voice != nil {
		return sapi.voice, nil
	}
	unknown, err := oleutil.CreateObject("SAPI.SpVoice")
	if err != nil {
		return nil, fmt.Errorf("建立 SAPI.SpVoice 失敗: %w", err)
	}
	voice, err := unknown.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		unknown.Release()
		return nil, fmt.Errorf("取得 SAPI IDispatch 失敗: %w", err)
	}
	sapi.unknown = unknown
	sapi.voice = voice
	sapi.created = true
	return voice, nil
}

// sapiListVoices 列所有 SAPI 語音（走 SAPI 執行緒確保 COM 已初始化）。
func sapiListVoices() ([]string, error) {
	var names []string
	var listErr error
	onSapiThread(func() {
		voice, err := getSpVoice()
		if err != nil {
			listErr = err
			return
		}
		res, err := oleutil.CallMethod(voice, "GetVoices")
		if err != nil {
			listErr = fmt.Errorf("SAPI GetVoices 失敗: %w", err)
			return
		}
		voices := res.ToIDispatch()
		if voices == nil {
			listErr = fmt.Errorf("SAPI 語音清單為 null")
			return
		}
		defer voices.Release()
		countRes, _ := oleutil.GetProperty(voices, "Count")
		count := int(countRes.Val)
		names = make([]string, 0, count)
		for i := 0; i < count; i++ {
			itemRes, _ := oleutil.CallMethod(voices, "Item", i)
			item := itemRes.ToIDispatch()
			if item == nil {
				continue
			}
			descRes, _ := oleutil.CallMethod(item, "GetDescription")
			names = append(names, descRes.ToString())
			item.Release()
		}
	})
	if listErr != nil {
		return nil, listErr
	}
	return names, nil
}

// sapiSelectVoice 依名稱（SAPI description 的子字串）選語音，重試 3 次。
func sapiSelectVoice(voice *ole.IDispatch, name string) error {
	if name == "" || name == "auto" {
		name = "Yunyang Online (Natural)"
	}
	res, err := oleutil.CallMethod(voice, "GetVoices")
	if err != nil {
		return fmt.Errorf("SAPI GetVoices 失敗: %w", err)
	}
	voices := res.ToIDispatch()
	if voices == nil {
		return fmt.Errorf("SAPI 語音清單為 null")
	}
	defer voices.Release()
	countRes, _ := oleutil.GetProperty(voices, "Count")
	count := int(countRes.Val)
	needle := strings.ToLower(name)

	var target *ole.IDispatch
	for i := 0; i < count; i++ {
		itemRes, _ := oleutil.CallMethod(voices, "Item", i)
		item := itemRes.ToIDispatch()
		if item == nil {
			continue
		}
		descRes, _ := oleutil.CallMethod(item, "GetDescription")
		desc := descRes.ToString()
		if strings.Contains(strings.ToLower(desc), needle) {
			target = item
			break
		}
		item.Release()
	}
	if target == nil {
		log.Printf("[tts/sapi] 找不到「%s」的語音，改用系統預設", name)
		return nil
	}
	defer target.Release()

	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		if _, err := oleutil.PutPropertyRef(voice, "Voice", target); err == nil {
			log.Printf("[tts/sapi] 已選語音: %s（第 %d 次）", name, attempt)
			return nil
		} else {
			lastErr = err
			if attempt < 3 {
				time.Sleep(600 * time.Millisecond)
			}
		}
	}
	log.Printf("[tts/sapi] 切換「%s」三次皆失敗: %v（改用系統預設）", name, lastErr)
	return nil
}

func minRune(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// sapiSetRate 把 UI 速度（0.5-2.0）映射到 SAPI Rate（-10..+10）。
func sapiSetRate(voice *ole.IDispatch, speed string) {
	rate := parseSpeed(speed)
	r := int((rate - 1.0) * 10.0)
	if r > 10 {
		r = 10
	}
	if r < -10 {
		r = -10
	}
	_, _ = oleutil.PutProperty(voice, "Rate", r)
	_, _ = oleutil.PutProperty(voice, "Volume", 100)
}

// SapiSpeak 用 SAPI 唸出文字（一次全灌入，Online proxy 自己串流）。
func SapiSpeak(text, voiceName, speed string) error {
	var err error
	onSapiThread(func() {
		voice, e := freshSpVoiceOnThread()
		if e != nil {
			err = e
			return
		}
		if e := sapiSelectVoice(voice, voiceName); e != nil {
			err = e
			return
		}
		sapiSetRate(voice, speed)
		pieces := sapiSplitSentences(text, 200)
		for _, p := range pieces {
			if _, e := oleutil.CallMethod(voice, "Speak", p, 1); e != nil {
				err = fmt.Errorf("SAPI Speak 失敗: %w", e)
				return
			}
		}
		log.Printf("[tts/sapi] SapiSpeak %d 字 / %d 段（語音=%s）前 120 字：%s",
			len(text), len(pieces), voiceName, minRune(text, 120))
	})
	return err
}

func freshSpVoiceOnThread() (*ole.IDispatch, error) {
	sapi.mu.Lock()
	defer sapi.mu.Unlock()
	if sapi.voice != nil {
		sapi.voice.Release()
		sapi.voice = nil
	}
	if sapi.unknown != nil {
		sapi.unknown.Release()
		sapi.unknown = nil
	}
	sapi.created = false
	unknown, err := oleutil.CreateObject("SAPI.SpVoice")
	if err != nil {
		return nil, fmt.Errorf("建立 SAPI.SpVoice 失敗: %w", err)
	}
	voice, err := unknown.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		unknown.Release()
		return nil, fmt.Errorf("取得 SAPI IDispatch 失敗: %w", err)
	}
	sapi.unknown = unknown
	sapi.voice = voice
	sapi.created = true
	return voice, nil
}

// SapiState 回傳 SpVoice State：0=ready, 1=speaking, 2=paused, 3=stopped。
func SapiState() (int, error) {
	sapi.mu.Lock()
	voice := sapi.voice
	created := sapi.created
	sapi.mu.Unlock()
	if !created || voice == nil {
		return 3, nil
	}
	res, err := oleutil.GetProperty(voice, "State")
	if err != nil {
		return 3, nil
	}
	return int(res.Val), nil
}

// sapiSplitSentences 依 rune 切句（中文每字 3 bytes，byte 切會切到半字）。
func sapiSplitSentences(text string, max int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	r := []rune(text)
	if len(r) <= max {
		return []string{text}
	}
	var out []string
	rest := r
	for len(rest) > max {
		cut := -1
		win := rest[:max]
		for i := len(win) - 1; i >= 0; i-- {
			switch win[i] {
			case '。', '！', '？', '.', '!', '?', '；', ';':
				cut = i + 1
				i = 0
			}
			if cut > 0 {
				break
			}
		}
		if cut <= 0 {
			cut = max
		}
		out = append(out, strings.TrimSpace(string(rest[:cut])))
		rest = rest[cut:]
	}
	if len(rest) > 0 {
		out = append(out, strings.TrimSpace(string(rest)))
	}
	var pieces []string
	for _, p := range out {
		if p != "" {
			pieces = append(pieces, p)
		}
	}
	return pieces
}

// releaseSpVoice 釋放 SpVoice（砍斷 Online 串流）。
func releaseSpVoice() {
	sapi.mu.Lock()
	defer sapi.mu.Unlock()
	if sapi.voice != nil {
		sapi.voice.Release()
		sapi.voice = nil
	}
	if sapi.unknown != nil {
		sapi.unknown.Release()
		sapi.unknown = nil
	}
	sapi.created = false
	log.Printf("[tts/sapi] SpVoice 已釋放")
}

// SapiStop 停止 SAPI 朗讀（釋放 COM 物件）。
func SapiStop() error {
	return onSapiThread(func() {
		if !sapi.created {
			return
		}
		sapi.mu.Lock()
		voice := sapi.voice
		sapi.mu.Unlock()
		if voice == nil {
			return
		}
		_, _ = oleutil.CallMethod(voice, "Stop")
		_, _ = oleutil.CallMethod(voice, "Speak", "", 1)
		releaseSpVoice()
		log.Printf("[tts/sapi] SapiStop 完成")
	})
}

// SapiVoiceInfo 是設定 UI 顯示的語音項目。
type SapiVoiceInfo struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Found bool   `json:"found"`
}

// SapiVoices 列所有 SAPI 語音（含 online / 在地自然 / 標準音），依語言家族分組。
func SapiVoices() []SapiVoiceInfo {
	all, err := sapiListVoices()
	if err != nil {
		log.Printf("[tts/sapi] 列語音失敗: %v", err)
		return []SapiVoiceInfo{}
	}
	type item struct {
		needle, label, family, kind string
	}
	var items []item
	for _, d := range all {
		dl := strings.ToLower(d)
		kind := "standard"
		if strings.Contains(dl, "natural") {
			kind = "natural"
		} else if strings.Contains(dl, "online") {
			kind = "online"
		}
		items = append(items, item{
			needle: sapiVoiceNeedleOf(d),
			label:  sapiVoiceLabelOf(d),
			family: sapiVoiceFamily(dl),
			kind:   kind,
		})
	}
	familyOrder := map[string]int{"simpl": 0, "trad": 1, "en": 2, "ja": 3, "other": 4}
	kindOrder := map[string]int{"natural": 0, "online": 1, "standard": 2}
	sort.Slice(items, func(a, b int) bool {
		fa, fb := familyOrder[items[a].family], familyOrder[items[b].family]
		if fa != fb {
			return fa < fb
		}
		ka, kb := kindOrder[items[a].kind], kindOrder[items[b].kind]
		if ka != kb {
			return ka < kb
		}
		return items[a].label < items[b].label
	})
	out := make([]SapiVoiceInfo, 0, len(items))
	for _, it := range items {
		out = append(out, SapiVoiceInfo{ID: it.needle, Label: it.label, Found: true})
	}
	return out
}

func sapiVoiceFamily(dl string) string {
	switch {
	case strings.Contains(dl, "chinese (mainland)"),
		strings.Contains(dl, "simplified, china"),
		strings.Contains(dl, "cantonese"):
		return "simpl"
	case strings.Contains(dl, "chinese (taiwan"),
		strings.Contains(dl, "taiwanese mandarin"):
		return "trad"
	case strings.Contains(dl, "english"):
		return "en"
	case strings.Contains(dl, "japanese"):
		return "ja"
	}
	return "other"
}

func sapiVoiceNeedleOf(desc string) string {
	s := strings.TrimPrefix(desc, "Microsoft ")
	if i := strings.Index(s, " - "); i >= 0 {
		s = s[:i]
	}
	return strings.ToLower(strings.TrimSpace(s))
}

func sapiVoiceLabelOf(desc string) string {
	name := sapiVoiceNeedleOf(desc)
	if r := []rune(name); len(r) > 0 {
		name = string(unicode.ToUpper(r[0])) + string(r[1:])
	}
	if i := strings.Index(desc, " - "); i >= 0 {
		name = name + "（" + strings.TrimSpace(desc[i+len(" - "):]) + "）"
	}
	return name
}

// SapiHasYunyang 判斷本機是否有 Yunyang Online (Natural) 語音。
func SapiHasYunyang() bool {
	all, err := sapiListVoices()
	if err != nil {
		return false
	}
	for _, d := range all {
		dl := strings.ToLower(d)
		if strings.Contains(dl, "yunyang") &&
			(strings.Contains(dl, "online") || strings.Contains(dl, "natural")) {
			return true
		}
	}
	return false
}

// SapiVoiceByLang 根據語言代碼前缀選出對應的 SAPI 語音（zh/en/ja），優先選 natural/online。
func SapiVoiceByLang(lang string) (string, error) {
	all, err := sapiListVoices()
	if err != nil {
		return "", err
	}
	if len(all) == 0 {
		return "", fmt.Errorf("未找到任何 SAPI 語音")
	}

	prefixes := []string{}
	langLower := strings.ToLower(lang)
	switch {
	case strings.HasPrefix(langLower, "zh"):
		prefixes = []string{"chinese", "中文", "zh"}
	case strings.HasPrefix(langLower, "en"):
		prefixes = []string{"english", "english", "en"}
	case strings.HasPrefix(langLower, "ja"):
		prefixes = []string{"japanese", "日文", "日语", "ja"}
	default:
		// 未知語言，回傳第一個 natural/online 語音，否則第一個
		for _, d := range all {
			dl := strings.ToLower(d)
			if strings.Contains(dl, "natural") || strings.Contains(dl, "online") {
				return d, nil
			}
		}
		return all[0], nil
	}

	// 優先選 natural/online 語音
	for _, pref := range prefixes {
		for _, d := range all {
			dl := strings.ToLower(d)
			if strings.Contains(dl, pref) && (strings.Contains(dl, "natural") || strings.Contains(dl, "online")) {
				return d, nil
			}
		}
	}
	// 次選：任何包含關鍵字的語音
	for _, pref := range prefixes {
		for _, d := range all {
			dl := strings.ToLower(d)
			if strings.Contains(dl, pref) {
				return d, nil
			}
		}
	}
	return "", fmt.Errorf("未找到語言 %s 對應的 SAPI 語音", lang)
}
