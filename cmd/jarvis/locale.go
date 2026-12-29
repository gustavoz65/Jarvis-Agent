package main

import "strings"

// portuguese is the language of the conversation and of setup. Administration stays in English.
var portuguese bool

// tr picks the text of the user's language.
func tr(en, pt string) string {
	if portuguese {
		return pt
	}
	return en
}

// speaksPortuguese follows JARVIS_LANG, then the locale of the system.
func speaksPortuguese(lookup func(string) (string, bool)) bool {
	for _, name := range []string{"JARVIS_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if v, _ := lookup(name); v != "" {
			return strings.HasPrefix(strings.ToLower(v), "pt")
		}
	}
	return strings.HasPrefix(strings.ToLower(systemLanguage()), "pt")
}
