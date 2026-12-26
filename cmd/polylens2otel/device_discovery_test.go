package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/rknightion/polylens2otel/internal/phoneclient"
	"github.com/rknightion/polylens2otel/internal/phonetarget"
)

func TestRuntimeRefreshesPhoneTargetsAndStream(t *testing.T) {
	var inventory atomic.Int32
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	subscriptions := make(chan []string, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/stream":
			recordDiscoverySubscription(ctx, w, r, subscriptions)
		case "/token":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"access_token":"canary","expires_in":3600}`)
		case "/graphql":
			w.Header().Set("Content-Type", "application/json")
			var edges string
			switch inventory.Load() {
			case 1:
				edges = `{"node":{"id":"moving","internalIp":"old.example"}},{"node":{"id":"pinned","internalIp":"ignored.example"}}`
			case 2:
				edges = `{"node":{"id":"moving","internalIp":"new.example"}},{"node":{"id":"pinned","internalIp":"ignored.example"}}`
			case 3:
				w.WriteHeader(http.StatusBadRequest)
				return
			case 4:
				edges = `{"node":{"id":"moving","internalIp":"new.example"}},{"node":{"id":"pinned","internalIp":"ignored.example"}},{"node":{"id":"overflow","internalIp":"overflow.example"}}`
			case 5:
				edges = `{"node":{"id":"moving","internalIp":"new.example"}}`
			}
			fmt.Fprintf(w, `{"data":{"tenant":{"inventory":{"deviceSearch":{"edges":[%s]}}}}}`, edges)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(srv.Close)
	for key, value := range map[string]string{
		"LENS__CLIENT_ID": "test", "LENS__CLIENT_SECRET": t.Name(), "LENS__TENANTS": "test",
		"LENS__TOKEN_URL": srv.URL + "/token", "LENS__GRAPHQL_URL": srv.URL + "/graphql",
		"LENS__STREAM__ENABLED": "true", "LENS__WEBSOCKET_URL": "ws" + strings.TrimPrefix(srv.URL, "http") + "/stream",
		"PHONE__ENABLED": "true", "PHONE__AUTH__FROM_LENS_POLICY": "false", "PHONE__AUTH__PASSWORD": t.Name(),
		"PHONE__TARGETS__PINNED": "override.example", "PHONE__CONFIG_PARAMS": "reg.1.address",
		"OTLP__ENDPOINT": srv.URL, "OTLP__PROTOCOL": "http", "OTLP__INSECURE": "true",
		"HEALTH__LISTEN": "127.0.0.1:0", "STATE__DIR": t.TempDir(), "CARDINALITY__MAX_DEVICES": "2",
		"PROFILING__PYROSCOPE__ENDPOINT": "", "COLLECTORS__LENS_DEVICES": "100ms", "COLLECTORS__PHONE_STATUS": "20ms",
		"COLLECTORS__PHONE_LINES": "20ms", "COLLECTORS__PHONE_CONFIG": "20ms", "COLLECTORS__PHONE_CALL_LOGS": "20ms",
		"COLLECTORS__PHONE_NETWORK_INFO": "20ms", "LOG__FORMAT": "json", "LOG__LEVEL": "info",
	} {
		t.Setenv("PL2O_"+key, value)
	}
	polled := make(chan discoveryPoll, 256)
	done := make(chan struct{})
	var exit int
	stderr := discoveryLog{started: make(chan struct{}), rejected: make(chan struct{}, 1)}
	go func() {
		defer close(done)
		exit = runWithPhoneFactory(ctx, nil, io.Discard, &stderr, func(cfg phoneclient.Config) (phonetarget.API, error) {
			return discoveryPhone{address: cfg.BaseURL, polled: polled}, nil
		})
	}()
	defer func() {
		cancel()
		<-done
		if exit != 0 {
			t.Errorf("runtime exited %d: %s", exit, stderr.String())
		}
	}()
	select {
	case <-stderr.started:
	case <-ctx.Done():
		t.Fatalf("runtime did not start with zero devices: %s", stderr.String())
	}
	if len(subscriptions) != 0 || len(polled) != 0 {
		t.Fatal("empty inventory started collecting or subscribed")
	}
	wantSubscription := func(want ...string) {
		t.Helper()
		select {
		case got := <-subscriptions:
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Fatalf("stream device IDs = %v, want %v", got, want)
			}
		case <-ctx.Done():
			t.Fatalf("stream did not subscribe to %v after Lens rediscovery", want)
		}
	}
	wantPolls := func(address string) {
		t.Helper()
		remaining := map[string]bool{"status": true, "lines": true, "config": true, "call logs": true, "network info": true}
		for len(remaining) > 0 {
			select {
			case got := <-polled:
				if got.address == address {
					delete(remaining, got.operation)
				}
				if got.address == "https://ignored.example" || got.address == "https://overflow.example" {
					t.Fatalf("polled unexpected target %s", got.address)
				}
			case <-ctx.Done():
				t.Fatalf("%s was not polled for %v", address, remaining)
			}
		}
	}
	inventory.Store(1)
	wantSubscription("moving", "pinned")
	wantPolls("https://old.example")
	wantPolls("https://override.example")

	inventory.Store(2)
	wantSubscription("moving", "pinned") // A new session even though the set of IDs is unchanged.
	wantPolls("https://new.example")

	for _, phase := range []int32{3, 4} { // Lens failure, then a successful response over the cap.
		for range len(stderr.rejected) {
			<-stderr.rejected
		}
		inventory.Store(phase)
		select {
		case <-stderr.rejected:
		case <-ctx.Done():
			t.Fatalf("runtime did not reject inventory in phase %d", phase)
		}
		// Observe fresh polls, rather than queued polls from the previous step.
		for range len(polled) {
			<-polled
		}
		wantPolls("https://new.example")
		wantPolls("https://override.example")
	}

	inventory.Store(5)
	wantSubscription("moving")
}

func recordDiscoverySubscription(ctx context.Context, w http.ResponseWriter, r *http.Request, subscriptions chan<- []string) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"graphql-transport-ws"}})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	var init struct{ Type string }
	if wsjson.Read(ctx, conn, &init) != nil || init.Type != "connection_init" {
		return
	}
	if wsjson.Write(ctx, conn, map[string]string{"type": "connection_ack"}) != nil {
		return
	}
	var subscribe struct {
		Type    string
		Payload struct {
			Variables struct{ DeviceIDs []string }
		}
	}
	if wsjson.Read(ctx, conn, &subscribe) != nil || subscribe.Type != "subscribe" {
		return
	}
	select {
	case subscriptions <- subscribe.Payload.Variables.DeviceIDs:
	case <-ctx.Done():
	}
	conn.Read(ctx)
}

type discoveryLog struct {
	syncBuffer
	started, rejected chan struct{}
}

func (b *discoveryLog) Write(p []byte) (int, error) {
	switch {
	case strings.Contains(string(p), `"msg":"polylens2otel started"`):
		close(b.started)
	case strings.Contains(string(p), `"msg":"could not refresh Lens devices"`):
		select {
		case b.rejected <- struct{}{}:
		default:
		}
	}
	return b.syncBuffer.Write(p)
}

type discoveryPoll struct{ address, operation string }

type discoveryPhone struct {
	phoneProbeAPI
	address string
	polled  chan<- discoveryPoll
}

func (p discoveryPhone) Probe(context.Context) (phoneclient.State, error) {
	return phoneclient.StateOK, nil
}
func (p discoveryPhone) record(op string) {
	select {
	case p.polled <- discoveryPoll{p.address, op}:
	default:
	}
}
func (p discoveryPhone) NetworkStats(ctx context.Context) (phoneclient.NetworkStats, error) {
	p.record("status")
	return p.phoneProbeAPI.NetworkStats(ctx)
}
func (p discoveryPhone) NetworkInfo(ctx context.Context) (phoneclient.NetworkInfo, error) {
	p.record("network info")
	return p.phoneProbeAPI.NetworkInfo(ctx)
}
func (p discoveryPhone) CallLogs(ctx context.Context) (phoneclient.CallLogs, error) {
	p.record("call logs")
	return p.phoneProbeAPI.CallLogs(ctx)
}
func (p discoveryPhone) LineInfo(ctx context.Context) ([]phoneclient.Line, error) {
	p.record("lines")
	return p.phoneProbeAPI.LineInfo(ctx)
}
func (p discoveryPhone) ConfigGet(ctx context.Context, params []string) (map[string]phoneclient.ConfigParam, []string, error) {
	if slices.Equal(params, []string{"reg.1.address"}) {
		p.record("config")
	}
	return p.phoneProbeAPI.ConfigGet(ctx, params)
}
