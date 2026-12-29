package connections

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"
)

// knock sends a request without credentials. A service that wants a sign-in answers 401.
func knock(ctx context.Context, address string) (*http.Request, *http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	return req, resp, err
}

// NeedsSignIn reports whether a service refuses who has no credentials.
func NeedsSignIn(ctx context.Context, address string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	_, resp, err := knock(ctx, address)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden, nil
}

// SignIn lets the user sign in to a service in the browser of this machine. The function show receives
// the address to open, and done is the page that the browser shows at the end.
func SignIn(ctx context.Context, address string, show func(string), done string) (Login, error) {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return Login{}, err
	}
	answers := make(chan *auth.AuthorizationResult, 1)
	refusals := make(chan error, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if problem := q.Get("error"); problem != "" {
			select {
			case refusals <- fmt.Errorf("the service refused the sign-in: %s", strings.TrimSpace(problem+" "+q.Get("error_description"))):
			default:
			}
		} else if q.Get("code") != "" {
			select {
			case answers <- &auth.AuthorizationResult{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss")}:
			default:
			}
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(done))
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = server.Serve(ln) }()
	defer func() {
		end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = server.Shutdown(end) // after the browser has its page
	}()

	var login Login
	handler, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		DynamicClientRegistrationConfig: &auth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
			ClientName: "Jarvis", RedirectURIs: []string{"http://" + ln.Addr().String() + "/callback"}, TokenEndpointAuthMethod: "none",
			GrantTypes: []string{"authorization_code", "refresh_token"}, ResponseTypes: []string{"code"}}},
		RequestRefreshToken: true, AcceptUnadvertisedIss: true,
		AuthorizationCodeFetcher: func(ctx context.Context, a *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			show(a.URL)
			select {
			case r := <-answers:
				return r, nil
			case err := <-refusals:
				return nil, err
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		NewTokenSource: func(_ context.Context, c *oauth2.Config, t *oauth2.Token) (oauth2.TokenSource, error) {
			login = Login{ClientID: c.ClientID, ClientSecret: c.ClientSecret, TokenURL: c.Endpoint.TokenURL, AuthStyle: c.Endpoint.AuthStyle,
				Access: t.AccessToken, Refresh: t.RefreshToken, Expires: t.Expiry}
			return oauth2.StaticTokenSource(t), nil
		},
	})
	if err != nil {
		return Login{}, err
	}
	req, resp, err := knock(ctx, address)
	if err != nil {
		return Login{}, err
	}
	if resp.StatusCode != http.StatusUnauthorized {
		_ = resp.Body.Close()
		return Login{}, fmt.Errorf("the service answered %s, and not that it needs a sign-in", resp.Status)
	}
	if err := handler.Authorize(ctx, req, resp); err != nil {
		return Login{}, err
	}
	if login.Access == "" {
		return Login{}, errors.New("the service gave no token")
	}
	return login, nil
}
