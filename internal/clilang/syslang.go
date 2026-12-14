package clilang

import "strings"

// parseAppleLanguages 解析 macOS 上 defaults read -g AppleLanguages 的输出，是偏好语言的属性列表数组，优先的在前：
//
//	(
//	    "zh-Hans-CN",
//	    en
//	)
func parseAppleLanguages(out []byte) []string {
	var langs []string
	for line := range strings.Lines(string(out)) {
		s := strings.Trim(strings.TrimSpace(line), `,"`)
		if s != "" && s != "(" && s != ")" {
			langs = append(langs, s)
		}
	}
	return langs
}
