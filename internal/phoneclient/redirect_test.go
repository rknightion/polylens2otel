package phoneclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestRedirectIsNotFollowed(t *testing.T) {
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var elsewhere atomic.Int32
			other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				elsewhere.Add(1)
			}))
			defer other.Close()
			server, _ := tlsServer(t, "482567908B97", func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, other.URL+"/elsewhere", status)
			})
			defer server.Close()

			state, err := newTestClient(server.URL, testMAC).Probe(context.Background())
			if err == nil || state != StateUnreachable {
				t.Errorf("Probe() = %q, %v; want unreachable with an HTTP status error", state, err)
			}
			if got := elsewhere.Load(); got != 0 {
				t.Errorf("requests to the redirect target = %d, want 0", got)
			}
		})
	}
}
