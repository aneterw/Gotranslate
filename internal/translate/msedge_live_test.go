//go:build livenet

package translate

import (
	"context"
	"testing"
	"time"
)

// 需網路：驗證微軟內建（legacy HMAC 簽章路）可翻。
// 根因：C# "ssG\MT" 尾端是 "GMT"（len=28），舊 Go 版誤加 "MT" → 簽章 401。
// 跑法：go test -tags "production rapidocr_nocgo" -run TestMsEdgeLive -v ./internal/translate/
func TestMsEdgeLive(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	for _, pair := range [][2]string{{"auto", "zh-Hant"}, {"en", "zh-Hant"}} {
		out, err := MicrosoftEdgeTranslate(ctx, pair[0], pair[1], "internal")
		if err != nil {
			t.Fatalf("from=%s 失敗: %v", pair[0], err)
		}
		t.Logf("from=%s OK: %q", pair[0], out)
	}
}
