package lensclient

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDevicePaginationRejectsRepeatedCursor(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cursors []string
	}{
		{"same_cursor", []string{"A", "A"}},
		{"cursor_cycle", []string{"A", "B", "A"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			token := fixture(t, "token.json")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/token" {
					_, _ = io.WriteString(w, token)
					return
				}
				i := int(requests.Add(1)) - 1
				// A terminal page keeps the reproducer finite even without cycle detection.
				if i >= len(tc.cursors) {
					_, _ = io.WriteString(w, `{"data":{"tenant":{"inventory":{"deviceSearch":{"pageInfo":{"hasNextPage":false},"edges":[]}}}}}`)
					return
				}
				var request struct {
					Variables struct {
						TenantID string `json:"tenantID"`
						Params   struct {
							PageSize  int     `json:"pageSize"`
							NextToken *string `json:"nextToken"`
						} `json:"params"`
					} `json:"variables"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Errorf("decode device request: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				params := request.Variables.Params
				if request.Variables.TenantID != "tenant-a" || params.PageSize != 17 {
					t.Errorf("page %d tenantID=%q pageSize=%d, want tenant-a and 17", i+1, request.Variables.TenantID, params.PageSize)
				}
				if i == 0 && params.NextToken != nil || i > 0 && (params.NextToken == nil || *params.NextToken != tc.cursors[i-1]) {
					t.Errorf("page %d did not use the expected continuation", i+1)
				}
				_, _ = fmt.Fprintf(w, `{"data":{"tenant":{"inventory":{"deviceSearch":{"pageInfo":{"hasNextPage":true,"nextToken":%q},"edges":[{"node":{"id":"device-a"}}]}}}}}`, tc.cursors[i])
			}))
			defer server.Close()

			devices, err := newTestClient(t, server.URL).Devices(t.Context(), "tenant-a")
			if got := int(requests.Load()); got != len(tc.cursors) {
				t.Errorf("followed a repeated cursor: made %d page requests, want %d", got, len(tc.cursors))
			}
			if err == nil || !strings.Contains(err.Error(), "repeated nextToken") || devices != nil {
				t.Errorf("Devices() = %v, %v; want no devices and a repeated nextToken error", devices, err)
			}
		})
	}
}
