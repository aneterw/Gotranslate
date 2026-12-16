// 簡體→繁體轉換（OpenCC-go），用於目標為繁中時的譯文後處理。
// 免費 MT 引擎繁中輸出常混入簡體字，翻完後統一過一次 S2T。
package translate

import (
	"sync"

	"github.com/ApesPlan/OpenCC-go"
)

var (
	s2tOnce sync.Once
	s2tCC   *opencc.OpenCC
	s2tErr  error
)

// SimplifiedToTraditional 用 OpenCC s2t 配置把簡體轉繁中。
// 引擎初始化失敗時原樣回傳。
func SimplifiedToTraditional(s string) string {
	if s == "" {
		return s
	}
	s2tOnce.Do(func() {
		s2tCC, s2tErr = opencc.New("s2t")
	})
	if s2tCC == nil {
		return s
	}
	out, err := s2tCC.Convert(s)
	if err != nil {
		return s
	}
	return out
}

// IsTraditional 判斷目標語言是否為繁體中文。
func IsTraditional(targetLang string) bool {
	switch targetLang {
	case "zh-Hant", "zh-TW", "zh-HK", "zh-Hant-Hans":
		return true
	}
	return false
}
