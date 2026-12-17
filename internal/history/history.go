// Package history 管理翻譯歷史（FIFO，預設 200 筆）。
// 存放位置：%APPDATA%\GoTranslate\history.json
package history

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Entry 是一筆翻譯歷史。
type Entry struct {
	ID        int       `json:"id"`
	Source    string    `json:"source"`
	Target    string    `json:"target"`
	SourceLang string   `json:"source_lang"`
	TargetLang string   `json:"target_lang"`
	Service   string    `json:"service"`
	CreatedAt time.Time `json:"created_at"`
}

var (
	mu       sync.Mutex
	entries  []Entry
	nextID   int
	lastLoad time.Time
	limit    = 200 // 執行期上限；啟動時 App.Startup 依 config.HistoryLimit 呼叫 SetLimit 更新
)

// Path 回傳歷史檔路徑。
func Path() string {
	roaming := os.Getenv("APPDATA")
	if roaming == "" {
		home, _ := os.UserHomeDir()
		roaming = filepath.Join(home, "AppData", "Roaming")
	}
	appDir := filepath.Join(roaming, "GoTranslate")
	_ = os.MkdirAll(appDir, 0755)
	return filepath.Join(appDir, "history.json")
}

// ensureLoaded 必要時從磁碟載入歷史。
func ensureLoaded() {
	if time.Since(lastLoad) < time.Second && len(entries) > 0 {
		return
	}
	data, err := os.ReadFile(Path())
	if err != nil {
		return
	}
	var h struct {
		NextID  int     `json:"next_id"`
		Entries []Entry `json:"entries"`
	}
	if err := json.Unmarshal(data, &h); err != nil {
		return
	}
	entries = h.Entries
	nextID = h.NextID
	lastLoad = time.Now()
}

// persist 寫回磁碟。
func persist() {
	h := struct {
		NextID  int     `json:"next_id"`
		Entries []Entry `json:"entries"`
	}{nextID, entries}
	data, _ := json.MarshalIndent(h, "", "  ")
	_ = os.WriteFile(Path(), data, 0644)
}

// Limit 回傳目前上限。
func Limit() int {
	mu.Lock()
	defer mu.Unlock()
	return limit
}

// SetLimit 設定上限（即時淘汰多餘筆）。
// 注意：persist 前必須 ensureLoaded — 啟動時呼叫 SetLimit 若記憶體還未載入，
// 直接 persist 會把磁碟上的既有歷史覆蓋成 entries:null（2026-12-16 事故）。
func SetLimit(n int) {
	mu.Lock()
	defer mu.Unlock()
	if n <= 0 {
		n = 200
	}
	limit = n
	ensureLoaded()
	if len(entries) > n {
		entries = entries[len(entries)-n:]
	}
	if len(entries) > 0 {
		persist()
	}
}

// Add 插入一筆歷史（FIFO，超出上限淘汰最舊的）。
// 同文同語言對（source + source_lang + target_lang）的舊筆不重複新增，
// 原地覆蓋 target / service / created_at（保留原 id，順序不變）。
func Add(source, target, sourceLang, targetLang, service string) {
	mu.Lock()
	defer mu.Unlock()
	ensureLoaded()
	for i := range entries {
		if entries[i].Source == source &&
			entries[i].SourceLang == sourceLang &&
			entries[i].TargetLang == targetLang {
			entries[i].Target = target
			entries[i].Service = service
			entries[i].CreatedAt = time.Now()
			persist()
			return
		}
	}
	nextID++
	entries = append(entries, Entry{
		ID:         nextID,
		Source:     source,
		Target:     target,
		SourceLang: sourceLang,
		TargetLang: targetLang,
		Service:    service,
		CreatedAt:  time.Now(),
	})
	// FIFO 淘汰
	if len(entries) > limit {
		entries = entries[len(entries)-limit:]
	}
	persist()
}

// Get 回傳全部歷史（舊 → 新）。
func Get() []Entry {
	mu.Lock()
	defer mu.Unlock()
	ensureLoaded()
	out := make([]Entry, len(entries))
	copy(out, entries)
	return out
}

// Remove 依 id 移除一筆。
func Remove(id int) {
	mu.Lock()
	defer mu.Unlock()
	ensureLoaded()
	for i, e := range entries {
		if e.ID == id {
			entries = append(entries[:i], entries[i+1:]...)
			break
		}
	}
	persist()
}

// Clear 清空歷史。
func Clear() {
	mu.Lock()
	defer mu.Unlock()
	entries = nil
	nextID = 0
	persist()
}
