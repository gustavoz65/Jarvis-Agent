package main

import (
	"fmt"
	"testing"
)

// Not parallel: the language belongs to the program.
func TestReasonsInPortuguese(t *testing.T) {
	defer func(before bool) { portuguese = before }(portuguese)
	portuguese = true
	for in, want := range map[string]string{
		changesOnly:         "esta ação muda alguma coisa",
		"publishes commits": "publica commits",
		`click button "Pay \"now\" on x" on https://shop.example/cart`:     `clica em botão "Pay \"now\" on x", em https://shop.example/cart`,
		`type into and submit text field "Search" on https://example.com/`: `digita e envia em campo "Search", em https://example.com/`,
		"click e12": "clica em e12",
		`double click on item "Report" in "Files" (explorer)`: `clica duas vezes em item "Report", em "Files" (explorer)`,
		`type the text in "Untitled" (notepad)`:               `digita o texto em "Untitled" (notepad)`,
		`press ctrl+s on "Body" in "Letter (1)" (winword)`:    `aperta ctrl+s em "Body", em "Letter (1)" (winword)`,
		"press volume_up": "aperta volume_up",
		`accept the dialog of the page: "Delete all?"`:                      `aceita o aviso da página: "Delete all?"`,
		`log in with the saved login "bank", on the site it was saved for`:  `entra com o login guardado "bank", no site para o qual ele foi guardado`,
		"send Page.reload to the page of https://example.com":               "envia Page.reload para a página de https://example.com",
		"the picture is sent as it is to the service of the model (nvidia)": "a imagem vai como está para o serviço do modelo (nvidia)",
		"something nobody translated":                                       "something nobody translated",
		`click button "a" on https://x.example and pay`:                     `click button "a" on https://x.example and pay`, // not understood whole, so not touched
	} {
		if got := translate(in); got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
	for _, id := range []string{"computer.shutdown", "computer_shutdown"} {
		if got := toolName(id); got != "Desligar o computador" {
			t.Errorf("%s is called %q", id, got)
		}
	}
	if got := toolName("tool_output_read"); got != "Ler o resto" {
		t.Errorf("a name with two underscores: %q", got)
	}
	for id, w := range toolWords {
		if w.en == "" || w.pt == "" || w.about == "" {
			t.Errorf("%s lacks words: %s", id, fmt.Sprint(w))
		}
	}
	portuguese = false
	if got := translate("publishes commits"); got != "publishes commits" {
		t.Errorf("in English: %q", got)
	}
}
