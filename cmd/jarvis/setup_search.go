package main

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/tools/web"
)

const searchKey = "JARVIS_SEARCH_API_KEY"

// search asks who finds pages on the web for the agent, and tries it.
func (w *wizard) search(ctx context.Context) error {
	w.say("%s", tr("Who searches the web for it?", "Quem busca na web para ele?"))
	names := []string{"searxng", "brave", "tavily", ""}
	w.options([]string{
		tr("SearXNG, on this machine: Docker runs it, without a key. Downloads about 100 MB.", "SearXNG, nesta máquina: o Docker roda, sem chave. Baixa uns 100 MB."),
		tr("Brave Search, with a key from brave.com/search/api.", "Brave Search, com uma chave de brave.com/search/api."),
		tr("Tavily, with a key from tavily.com.", "Tavily, com uma chave de tavily.com."),
		tr("Nobody: it only opens addresses it knows.", "Ninguém: ele só abre endereços que já conhece."),
	})
	def := "4"
	if i := slices.Index(names, w.set["JARVIS_SEARCH_PROVIDER"]); i >= 0 && w.set["JARVIS_SEARCH_PROVIDER"] != "" {
		def = "1234"[i : i+1]
	}
	for {
		choice, err := w.choose(ctx, tr("Which one?", "Qual?"), def, "1", "2", "3", "4")
		if err != nil {
			return err
		}
		w.forgetContainer(searchContainer)
		delete(w.set, "JARVIS_SEARCH_URL")
		name := names[choice[0]-'1']
		if w.set["JARVIS_SEARCH_PROVIDER"] = name; name == "" {
			delete(w.set, "JARVIS_SEARCH_PROVIDER")
			return nil
		}
		if name == "searxng" {
			err = w.localSearch(ctx)
		} else if err := w.credential(ctx, searchKey, tr("Key:", "Chave:")); err != nil {
			return err
		}
		if err == nil {
			err = w.trySearch(ctx)
		}
		if err == nil {
			w.say("%s", tr("The search works.", "A busca funciona."))
			return nil
		}
		w.failed(err)
		again, askErr := w.yes(ctx, tr("Change the answer?", "Mudar a resposta?"), true)
		if askErr != nil || !again {
			return askErr
		}
	}
}

func (w *wizard) localSearch(ctx context.Context) error {
	if err := w.docker(ctx); err != nil {
		return err
	}
	if err := download(ctx, searchImage, w.interactive()); err != nil {
		return err
	}
	w.busy(tr("starting the search", "subindo a busca"))
	defer w.rest()
	address, err := ensureSearch(ctx)
	if err == nil {
		w.set["JARVIS_SEARCH_URL"] = address
		w.useContainer(searchContainer)
	}
	return err
}

func (w *wizard) trySearch(ctx context.Context) error {
	w.busy(tr("trying a search", "testando uma busca"))
	defer w.rest()
	return findSomething(ctx, func(name string) string { return w.set[name] })
}

func findSomething(ctx context.Context, value func(string) string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	s, err := web.NewSearch(value("JARVIS_SEARCH_PROVIDER"), value("JARVIS_SEARCH_URL"), value(searchKey))
	if err == nil {
		_, err = s.Find(ctx, "golang", 3)
	}
	return err
}

// useContainer starts a container with Jarvis.
func (w *wizard) useContainer(name string) {
	w.forgetContainer(name)
	w.set["JARVIS_CONTAINERS"] = strings.Trim(w.set["JARVIS_CONTAINERS"]+","+name, ",")
}

// forgetContainer stops starting a container with Jarvis. The container and its data stay.
func (w *wizard) forgetContainer(name string) {
	names := slices.DeleteFunc(strings.Split(w.set["JARVIS_CONTAINERS"], ","), func(n string) bool { return n == name || n == "" })
	if w.set["JARVIS_CONTAINERS"] = strings.Join(names, ","); len(names) == 0 {
		delete(w.set, "JARVIS_CONTAINERS")
	}
}
