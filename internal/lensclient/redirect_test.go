package lensclient

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestRedirectIsNotFollowed(t *testing.T) {
	for _, path := range []string{"/token", "/graphql"} {
		for name, supplied := range map[string]*http.Client{"default client": nil, "supplied client": {}} {
			t.Run(name+path, func(t *testing.T) {
				var elsewhere atomic.Int32
				other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
					elsewhere.Add(1)
				}))
				defer other.Close()
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == path {
						http.Redirect(w, r, other.URL+"/elsewhere", http.StatusTemporaryRedirect)
						return
					}
					_, _ = io.WriteString(w, fixture(t, "token.json"))
				}))
				defer server.Close()

				c, err := New(Config{TokenURL: server.URL + "/token", GraphQLURL: server.URL + "/graphql", ClientID: "client", ClientSecret: "secret", MaxAttempts: 1, HTTPClient: supplied})
				if err != nil {
					t.Fatal(err)
				}
				err = c.Query(context.Background(), "query { tenants { id } }", nil, nil)
				var httpErr *HTTPError
				if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusTemporaryRedirect {
					t.Errorf("Query() error = %v, want HTTP 307", err)
				}
				if got := elsewhere.Load(); got != 0 {
					t.Errorf("requests to the redirect target = %d, want 0", got)
				}
				if supplied != nil && supplied.CheckRedirect != nil {
					t.Error("New changed the caller's HTTP client")
				}
			})
		}
	}
}
