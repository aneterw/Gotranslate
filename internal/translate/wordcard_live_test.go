//go:build livenet

package translate

import (
	"context"
	"testing"
	"time"
)

// 需網路的 live 測試：驗證 word 頁 __NEXT_DATA__ 解析路徑。
// 跑法：go test -tags "production rapidocr_nocgo" -run TestKingsoftWordCardLive ./internal/translate/
func TestKingsoftWordCardLive(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	card, err := KingsoftWordCard(ctx, "help")
	if err != nil {
		t.Fatalf("抓取失敗: %v", err)
	}
	if !card.Found {
		t.Fatalf("help 應有卡片, 得 %+v", card)
	}
	if card.Word == "" {
		t.Error("word 為空")
	}
	if len(card.Parts) == 0 {
		t.Error("parts 為空")
	}
	if card.Past != "helped" {
		t.Errorf("past = %q, want helped", card.Past)
	}
	t.Logf("card word=%q parts=%d plural=%q past=%q ing=%q third=%q",
		card.Word, len(card.Parts), card.Plural, card.Past, card.Ing, card.Third)
}

func TestIsWordUnit(t *testing.T) {
	cases := map[string]bool{
		"help": true, "co-operate": true, "it's": true,
		"": false, "hello world": false, "你好": false, "a2": false,
	}
	for in, want := range cases {
		if got := IsWord(in); got != want {
			t.Errorf("IsWord(%q) = %v, want %v", in, got, want)
		}
	}
}
