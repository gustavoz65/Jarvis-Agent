package web

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

func TestSearch(t *testing.T) {
	const query = "preço do café & chá"
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked := r.URL.Query().Get("q")
		switch r.URL.Path {
		case "/search":
			if r.Method == http.MethodPost {
				var in struct {
					Query string `json:"query"`
					Max   int    `json:"max_results"`
				}
				_ = json.NewDecoder(r.Body).Decode(&in)
				if r.Header.Get("Authorization") != "Bearer k" || in.Query != query || in.Max != 2 {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				_, _ = io.WriteString(w, `{"results":[{"title":"Tea","url":"https://tea.test","content":"Leaves"}]}`)
				return
			}
			if asked == "silence" {
				_, _ = io.WriteString(w, `{"results":[],"unresponsive_engines":[["google","timeout"]]}`)
				return
			}
			if asked != query || r.URL.Query().Get("format") != "json" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_, _ = io.WriteString(w, `{"results":[{"title":"A\n page","url":"https://a.test","content":"First","publishedDate":"2026-01-02T00:00:00"},{"title":"bad","url":"javascript:x"},{"title":"B","url":"https://b.test"},{"title":"C","url":"https://c.test"}]}`)
		case "/res/v1/web/search":
			if r.Header.Get("X-Subscription-Token") != "k" || asked != query || r.URL.Query().Get("count") != "2" {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			_, _ = io.WriteString(w, `{"web":{"results":[{"title":"Caf&eacute;","url":"https://cafe.test","description":"The <strong>price</strong>"}]}}`)
		}
	}))
	defer site.Close()
	find := func(name, key, query string) (string, error) {
		s, err := NewSearch(name, site.URL+"/", key)
		if err != nil {
			t.Fatal(err)
		}
		args, _ := json.Marshal(map[string]any{"query": query, "count": 2})
		r, err := s.Execute(t.Context(), tools.Call{Args: args})
		return r.Text, err
	}
	for name, want := range map[string]string{
		"searxng": "1. A page\n   https://a.test\n   2026-01-02T00:00:00\n   First\n2. B\n   https://b.test\n",
		"brave":   "1. Café\n   https://cafe.test\n   The price\n",
		"tavily":  "1. Tea\n   https://tea.test\n   Leaves\n",
	} {
		if out, err := find(name, "k", query); err != nil || out != want {
			t.Errorf("%s: %q, %v", name, out, err)
		}
	}
	for _, name := range []string{"brave", "tavily"} {
		if out, err := find(name, "wrong", query); err == nil || strings.Contains(err.Error(), "wrong") {
			t.Errorf("%s with a bad key: %q %v", name, out, err)
		}
		if _, err := NewSearch(name, "", ""); err == nil || !strings.Contains(err.Error(), "JARVIS_SEARCH_API_KEY") {
			t.Errorf("%s without a key: %v", name, err)
		}
	}
	if _, err := find("searxng", "", "silence"); err == nil || !strings.Contains(err.Error(), "google") {
		t.Errorf("silent engines: %v", err)
	}
	if _, err := NewSearch("searxng", "", ""); err == nil {
		t.Error("searxng without an address was accepted")
	}
	call := tools.Call{Args: json.RawMessage(fmt.Sprintf(`{"query":"who has ghp_%s"}`, strings.Repeat("a1B2", 9)))}
	if a := (*Search)(nil).Assess(t.Context(), call); a.Verdict != permissions.Deny {
		t.Error("a credential would be sent to the search service")
	}
}
