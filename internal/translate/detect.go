// Detect 依文字內容粗判語言，回傳語言代碼。
// 優先序：
//   1. 有日文假名（平/片假名）→ ja
//   2. 有 CJK 漢字 → 依繁中特徵字判 zh-Hant / zh-Hans
//   3. 純西文字母 → en
//   4. 都無 → ""（交給服務端 auto）
//
// 關鍵：純英文（"hello world"）不會被誤判成中文，因為只有真的出現
// 漢字（0x4E00-0x9FFF）才會進入 zh 判斷。
package translate

func Detect(text string) string {
	ja, zh, la := 0, 0, 0
	for _, r := range text {
		switch {
		case r >= 0x3040 && r <= 0x30FF: // 平假名 + 片假名
			ja++
		case r >= 0x4E00 && r <= 0x9FFF: // CJK 統一漢字
			zh++
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			la++
		}
	}
	// 日文字：有假名
	if ja > 0 {
		return "ja"
	}
	// 中文：有漢字。純西文（la>0, zh==0）不會進這裡。
	if zh > 0 {
		// 繁中特徵字：「東書馬語後門開問題經過時會對學說請還給見發報點車長電關記講聽讓認誰雙歲團萬習寫許驗葉壓藥頁閱」等，
		// 簡中會寫成「东书马语后门头问题经过时对学说请还给见发包点车长电关记讲听让认谁双岁团万写许验叶压药页阅」。
		// 出現任一繁中特徵字 → zh-Hant，否則 zh-Hans。
		tradChars := "東書馬語後門開問題經過時會對學說請還給見發報點車長電關記講聽讓認誰雙歲團萬習寫許驗葉壓藥頁閱東車長電關記講聽讓認誰雙歲團萬學說請還給見發報點"
		for _, r := range text {
			for _, c := range tradChars {
				if r == c {
					return "zh-Hant"
				}
			}
		}
		return "zh-Hans"
	}
	// 純西文
	if la > 0 {
		return "en"
	}
	return "" // 未知，讓服務端 auto
}
