package phone

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rknightion/polylens2otel/internal/lensclient"
	"github.com/rknightion/polylens2otel/internal/phoneclient"
	"github.com/rknightion/polylens2otel/internal/phonetarget"
	"github.com/rknightion/polylens2otel/internal/telemetry"
	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
	"github.com/rknightion/polylens2otel/internal/telemetrytest"
)

func TestPhoneTargetConcurrency(t *testing.T) {
	t.Parallel()
	t.Run("poll", func(t *testing.T) {
		fleet, targets, _ := newSlowFleet()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		r := telemetrytest.New()
		done := make(chan struct{})
		var err error
		go func() {
			defer close(done)
			err = NewStatus(targets, time.Second).Collect(ctx, r.Emitter())
		}()
		defer func() { cancel(); <-done }()
		fleet.expectOverlap(t, ctx)
		close(fleet.releaseResponsive)
		select {
		case <-fleet.healthyRead:
		case <-ctx.Done():
			t.Fatal("healthy phone did not collect network stats while the first probe hung")
		}
		close(fleet.releaseSlow)
		<-done
		if err != nil {
			t.Fatal(err)
		}
		fleet.expectBound(t)
		for _, target := range targets {
			assertMetric(t, r, semconv.PolyphoneUptimeSecondsName, 60, map[string]string{string(semconv.DeviceIDKey): target.Device.ID})
		}
	})
	t.Run("resolve", func(t *testing.T) {
		fleet, targets, devices := newSlowFleet()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		apis := make(map[string]API, len(targets))
		for i, target := range targets {
			apis["https://"+devices[i].InternalIP] = target.API
		}
		resolver, err := phonetarget.New(phonetarget.Config{NewClient: func(cfg phoneclient.Config) (phonetarget.API, error) {
			return apis[cfg.BaseURL], nil
		}}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		var resolved []phonetarget.Target
		done := make(chan struct{})
		go func() {
			defer close(done)
			resolved, err = resolver.Resolve(ctx, devices)
		}()
		defer func() { cancel(); <-done }()
		fleet.expectOverlap(t, ctx)
		close(fleet.releaseResponsive)
		select {
		case <-fleet.healthyProbe:
		case <-ctx.Done():
			t.Fatal("healthy phone probe did not finish while the first probe hung")
		}
		close(fleet.releaseSlow)
		<-done
		if err != nil {
			t.Fatal(err)
		}
		fleet.expectBound(t)
		var got, want []string
		for _, target := range resolved {
			got = append(got, target.Device.ID)
		}
		for _, device := range devices {
			want = append(want, device.ID)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("resolved IDs = %v, want %v in inventory order", got, want)
		}
	})
	t.Run("errors", func(t *testing.T) {
		a, b, c := pollingPhone(), pollingPhone(), pollingPhone()
		a.networkStats.RxPackets = "bad"
		b.readErr = errors.New("synthetic read failure")
		targets := []Target{
			{Device: telemetry.Device{ID: "invalid"}, API: a},
			{Device: telemetry.Device{ID: "unreachable"}, API: b},
			{Device: telemetry.Device{ID: "healthy"}, API: c},
		}
		r := telemetrytest.New()
		err := NewStatus(targets, time.Second).Collect(t.Context(), r.Emitter())
		if !errors.Is(err, b.readErr) || !strings.Contains(err.Error(), "invalid received packet count") {
			t.Fatalf("expected joined validation and handset read errors, got %v", err)
		}
		assertMetric(t, r, semconv.PolyphoneUptimeSecondsName, 60, map[string]string{string(semconv.DeviceIDKey): "healthy"})
	})
}

type slowFleet struct {
	slowStarted, releaseSlow, releaseResponsive  chan struct{}
	responsiveStarted, healthyRead, healthyProbe chan struct{}
	active, peak                                 atomic.Int32
}

func newSlowFleet() (*slowFleet, []Target, []lensclient.Device) {
	fleet := &slowFleet{
		slowStarted: make(chan struct{}), releaseSlow: make(chan struct{}), releaseResponsive: make(chan struct{}),
		responsiveStarted: make(chan struct{}, 8), healthyRead: make(chan struct{}, 8), healthyProbe: make(chan struct{}, 8),
	}
	var targets []Target
	var devices []lensclient.Device
	for i := range 8 {
		id := fmt.Sprintf("handset-%d", i)
		targets = append(targets, Target{Device: telemetry.Device{ID: id}, API: slowFleetPhone{pollingPhone(), fleet, i == 0}})
		devices = append(devices, lensclient.Device{ID: id, InternalIP: id + ".example"})
	}
	return fleet, targets, devices
}

func (f *slowFleet) expectOverlap(t *testing.T, ctx context.Context) {
	t.Helper()
	select {
	case <-f.slowStarted:
	case <-ctx.Done():
		t.Fatal("first phone probe did not start")
	}
	// A small fleet should keep three useful slots when one handset hangs.
	for range 3 {
		select {
		case <-f.responsiveStarted:
		case <-ctx.Done():
			t.Fatal("healthy phone probes waited for the hanging handset")
		}
	}
}

func (f *slowFleet) expectBound(t *testing.T) {
	t.Helper()
	if got := f.peak.Load(); got > 4 {
		t.Fatalf("peak concurrent handset probes = %d, want at most four", got)
	}
}

type slowFleetPhone struct {
	*pollingAPI
	fleet *slowFleet
	slow  bool
}

func (p slowFleetPhone) Probe(ctx context.Context) (phoneclient.State, error) {
	active := p.fleet.active.Add(1)
	defer p.fleet.active.Add(-1)
	for peak := p.fleet.peak.Load(); active > peak && !p.fleet.peak.CompareAndSwap(peak, active); peak = p.fleet.peak.Load() {
	}
	wait := p.fleet.releaseResponsive
	if p.slow {
		close(p.fleet.slowStarted)
		wait = p.fleet.releaseSlow
	} else {
		p.fleet.responsiveStarted <- struct{}{}
	}
	select {
	case <-wait:
		if !p.slow {
			p.fleet.healthyProbe <- struct{}{}
		}
		return phoneclient.StateOK, nil
	case <-ctx.Done():
		return phoneclient.StateUnreachable, ctx.Err()
	}
}

func (p slowFleetPhone) NetworkStats(ctx context.Context) (phoneclient.NetworkStats, error) {
	if !p.slow {
		p.fleet.healthyRead <- struct{}{}
	}
	return p.pollingAPI.NetworkStats(ctx)
}
