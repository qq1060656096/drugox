package clilang

import "golang.org/x/sys/windows"

// osLanguages 返回 Windows 用户偏好的界面语言，优先的在前。
func osLanguages() []string {
	langs, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	if err != nil {
		return nil
	}
	return langs
}
