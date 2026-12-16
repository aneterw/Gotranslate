// 獨立驗證 GoTranslate 翻譯引擎（不靠 Wails，直接灌 http）。
// 用法：go run ./cmd/probe "hello world" [sourceLang] [targetLang]
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"gotranslate/internal/translate"
)

func main() {
	args := os.Args[1:]
	text := "hello world"
	src, tgt := "auto", "zh-Hant"
	if len(args) > 0 {
		text = args[0]
	}
	if len(args) > 1 {
		src = args[1]
	}
	if len(args) > 2 {
		tgt = args[2]
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()

	fmt.Printf("== 來源=%q 目標=%q 文字=%q\n", src, tgt, text)
	_ = ctx
	run(ctx, "Google", func() (string, error) {
		return translate.GoogleTranslate(ctx, src, tgt, text)
	})
	run(ctx, "彩雲", func() (string, error) {
		return translate.CaiyunTranslate(ctx, src, tgt, text)
	})
	run(ctx, "金山", func() (string, error) {
		return translate.KingsoftTranslate(ctx, src, tgt, text)
	})
}

func run(ctx context.Context, name string, fn func() (string, error)) {
	start := time.Now()
	out, err := fn()
	ms := time.Since(start).Milliseconds()
	if err != nil {
		log.Printf("  %-6s 失敗 (%dms): %v", name, ms, err)
		return
	}
	fmt.Printf("  %-6s OK (%dms): %s\n", name, ms, out)
}
