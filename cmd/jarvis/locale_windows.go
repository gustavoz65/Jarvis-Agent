package main

import "golang.org/x/sys/windows"

func systemLanguage() string {
	if all, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME); err == nil && len(all) > 0 {
		return all[0]
	}
	return ""
}
