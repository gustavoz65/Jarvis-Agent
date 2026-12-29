package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/security"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

// hit is a page that a search found.
type hit struct {
	Title   string
	URL     string
	Snippet string
	Date    string
}

// engine knows how to ask one search service.
type engine struct {
	base    string // where the service is, unless the configuration says another
	needs   string // the setting it does not work without
	request func(ctx context.Context, base, key, query string, count int) (*http.Request, error)
	hits    func([]byte) ([]hit, error)
}

// engines are the search services, by the name in the configuration.
var engines = map[string]engine{
	"searxng": {needs: "JARVIS_SEARCH_URL",
		request: func(ctx context.Context, base, _, query string, _ int) (*http.Request, error) {
			return http.NewRequestWithContext(ctx, http.MethodGet, base+"/search?"+url.Values{"q": {query}, "format": {"json"}}.Encode(), nil)
		},
		hits: func(raw []byte) ([]hit, error) {
			var out struct {
				Results []struct {
					Title, URL, Content, PublishedDate string
				}
				Unresponsive [][]any `json:"unresponsive_engines"`
			}
			err := json.Unmarshal(raw, &out)
			var hits []hit
			for _, r := range out.Results {
				hits = append(hits, hit{r.Title, r.URL, r.Content, r.PublishedDate})
			}
			if err == nil && len(hits) == 0 && len(out.Unresponsive) > 0 {
				err = fmt.Errorf("the search engines behind it did not answer: %v", out.Unresponsive)
			}
			return hits, err
		}},
	"brave": {base: "https://api.search.brave.com", needs: "JARVIS_SEARCH_API_KEY",
		request: func(ctx context.Context, base, key, query string, count int) (*http.Request, error) {
			r, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/res/v1/web/search?"+url.Values{"q": {query}, "count": {strconv.Itoa(count)}}.Encode(), nil)
			if err == nil {
				r.Header.Set("X-Subscription-Token", key)
			}
			return r, err
		},
		hits: func(raw []byte) ([]hit, error) {
			var out struct {
				Web struct {
					Results []struct {
						Title, URL, Description string
						Age                     string `json:"page_age"`
					}
				}
			}
			err := json.Unmarshal(raw, &out)
			var hits []hit
			for _, r := range out.Web.Results {
				hits = append(hits, hit{Text(r.Title), r.URL, Text(r.Description), r.Age})
			}
			return hits, err
		}},
	"tavily": {base: "https://api.tavily.com", needs: "JARVIS_SEARCH_API_KEY",
		request: func(ctx context.Context, base, key, query string, count int) (*http.Request, error) {
			body, err := json.Marshal(map[string]any{"query": query, "max_results": count})
			if err != nil {
				return nil, err
			}
			r, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/search", bytes.NewReader(body))
			if err == nil {
				r.Header.Set("Authorization", "Bearer "+key)
				r.Header.Set("Content-Type", "application/json")
			}
			return r, err
		},
		hits: func(raw []byte) ([]hit, error) {
			var out struct {
				Results []struct {
					Title, URL, Content string
					Published           string `json:"published_date"`
				}
			}
			err := json.Unmarshal(raw, &out)
			var hits []hit
			for _, r := range out.Results {
				hits = append(hits, hit{r.Title, r.URL, r.Content, r.Published})
			}
			return hits, err
		}},
}

// Search finds pages with the service of the configuration. Its address comes from there and not from
// the model, so it may be on the private network.
type Search struct {
	engine
	base, key string
	http      *http.Client
}

// NewSearch uses the service with the given name.
func NewSearch(name, base, key string) (*Search, error) {
	e, ok := engines[name]
	switch {
	case !ok:
		return nil, fmt.Errorf("there is no search service %q", name)
	case base == "" && e.base == "", key == "" && e.needs == "JARVIS_SEARCH_API_KEY":
		return nil, fmt.Errorf("%s needs %s", name, e.needs)
	case base == "":
		base = e.base
	}
	return &Search{e, strings.TrimRight(base, "/"), key, &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("the search service redirected, and the key is not for another site")
	}}}, nil
}

// Definition implements tools.Tool.
func (*Search) Definition() tools.Definition {
	return tools.Definition{ID: "web.search", Effect: permissions.Read, Location: tools.Remote, Untrusted: true, Idempotent: true, Timeout: 30 * time.Second,
		Permissions: []string{permissions.NetFetch},
		Description: "Search the web. Returns titles, addresses and short excerpts; read a page with web_fetch before relying on it.",
		Parameters:  `{"type":"object","additionalProperties":false,"required":["query"],"properties":{"query":{"type":"string","minLength":1,"maxLength":400},"count":{"type":"integer","minimum":1,"maximum":20,"description":"Default 8"}}}`}
}

// Assess implements tools.Assessor.
func (*Search) Assess(_ context.Context, c tools.Call) tools.Assessment {
	var a struct{ Query string }
	if c.Bind(&a) == nil && security.HasSecret(a.Query) {
		return tools.Assessment{Verdict: permissions.Deny, Reason: "the search seems to carry a credential"}
	}
	return tools.Assessment{}
}

// Execute implements tools.Tool.
func (s *Search) Execute(ctx context.Context, c tools.Call) (tools.Result, error) {
	a := struct {
		Query string
		Count int
	}{Count: 8}
	if err := c.Bind(&a); err != nil {
		return tools.Result{}, err
	}
	hits, err := s.Find(ctx, a.Query, a.Count)
	if err != nil {
		return tools.Result{}, err
	}
	var b strings.Builder
	for i, h := range hits {
		fmt.Fprintf(&b, "%d. %s\n   %s\n", i+1, line(h.Title, 200), h.URL)
		if h.Date != "" {
			fmt.Fprintf(&b, "   %s\n", line(h.Date, 40))
		}
		if h.Snippet != "" {
			fmt.Fprintf(&b, "   %s\n", line(h.Snippet, 500))
		}
	}
	if len(hits) == 0 {
		b.WriteString("Nothing was found.")
	}
	return tools.Text(b.String()), nil
}

// Find runs a search.
func (s *Search) Find(ctx context.Context, query string, count int) ([]hit, error) {
	req, err := s.request(ctx, s.base, s.key, query, count)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		var u *url.Error // it repeats the address
		if errors.As(err, &u) {
			err = u.Err
		}
		return nil, tools.Failf(tools.KindUnavailable, "the search service did not answer: %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	switch {
	case err != nil:
		return nil, tools.Failf(tools.KindUnavailable, "the search service did not finish its answer: %v", err)
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, tools.Failf(tools.KindUnavailable, "the search service has a limit, which was reached; try later")
	case resp.StatusCode != http.StatusOK:
		return nil, tools.Failf(tools.KindUnavailable, "the search service answered %s", resp.Status)
	}
	hits, err := s.hits(raw)
	if err != nil {
		return nil, tools.Failf(tools.KindUnavailable, "the search did not work: %v", err)
	}
	hits = slices.DeleteFunc(hits, func(h hit) bool { return !strings.HasPrefix(h.URL, "http") })
	return hits[:min(len(hits), count)], nil
}

// line puts a text on one line of at most n letters.
func line(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
