// Detect 依文字內容粗判語言，回傳語言代碼。
// 優先序（文字含該字符即計數，誰有誰判）：
//   1. 日文假名（平/片假名）→ ja
//   2. 韓文 Hangul → ko
//   3. 西里爾 → ru
//   4. 阿拉伯 → ar
//   5. 泰文 → th
//   6. 希臘 → el
//   7. 希伯來 → he
//   8. CJK 漢字 → 依繁中特徵字判 zh-Hant / zh-Hans
//   9. 純西文字母 → en
//  10. 都無 → ""（交給服務端 auto）
//
// 用途：來源語言 auto 時替各引擎給出具體語言碼，避免引擎自身的
// auto 路由（例：iciba 的 auto 路徑內部借道 Google 做偵測+翻譯）。
package translate

func Detect(text string) string {
	ja, ko, cyr, ar, th, el, he, zh, la := 0, 0, 0, 0, 0, 0, 0, 0, 0
	for _, r := range text {
		switch {
		case r >= 0x3040 && r <= 0x30FF: // 平假名 + 片假名
			ja++
		case r >= 0x4E00 && r <= 0x9FFF: // CJK 統一漢字
			zh++
		case r >= 0xAC00 && r <= 0xD7A3: // 韓文 Hangul
			ko++
		case r >= 0x0400 && r <= 0x04FF: // 西里爾
			cyr++
		case r >= 0x0600 && r <= 0x06FF: // 阿拉伯
			ar++
		case r >= 0x0E00 && r <= 0x0E7F: // 泰文
			th++
		case r >= 0x0370 && r <= 0x03FF: // 希臘
			el++
		case r >= 0x0590 && r <= 0x05FF: // 希伯來
			he++
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			la++
		}
	}
	switch {
	case ja > 0:
		return "ja"
	case ko > 0:
		return "ko"
	case cyr > 0:
		return "ru"
	case ar > 0:
		return "ar"
	case th > 0:
		return "th"
	case el > 0:
		return "el"
	case he > 0:
		return "he"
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
