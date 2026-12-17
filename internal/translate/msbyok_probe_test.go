//go:build livenet

package translate

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 需網路：用使用者實際的 BYOK 微軟金鑰驗證 fallback 可用。需網路。
func TestMsByokLive(t *testing.T) {
	cfgPath := filepath.Join(os.Getenv("APPDATA"), "GoTranslate", "config.json")
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Skipf("讀不到 config: %v", err)
	}
	var cfg struct {
		Services map[string]struct {
			Key      string `json:"key"`
			Endpoint string `json:"endpoint"`
			Region   string `json:"region"`
		} `json:"services"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		t.Skip("config 解析失敗")
	}
	ms := cfg.Services["microsoft"]
	if ms.Key == "" {
		t.Skip("未設 BYOK 微軟金鑰")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := MicrosoftTranslate(ctx, "en", "zh-Hant", "internal", MicrosoftConfig{Key: ms.Key, Endpoint: ms.Endpoint, Region: ms.Region})
	if err != nil {
		t.Fatalf("BYOK 微軟失敗: %v", err)
	}
	t.Logf("BYOK 微軟 OK: %s", out)
}
