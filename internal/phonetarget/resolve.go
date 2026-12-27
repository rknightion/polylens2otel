// Package phonetarget turns Lens inventory addresses into identity-checked,
// read-only phone clients. It never scans for phones.
package phonetarget

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/rknightion/polylens2otel/internal/config"
	"github.com/rknightion/polylens2otel/internal/lensclient"
	"github.com/rknightion/polylens2otel/internal/phoneclient"
	"github.com/rknightion/polylens2otel/internal/telemetry"
	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
)

// API is the phone-client surface consumed by the phone collectors.
type API interface {
	Probe(context.Context) (phoneclient.State, error)
	NetworkStats(context.Context) (phoneclient.NetworkStats, error)
	NetworkInfo(context.Context) (phoneclient.NetworkInfo, error)
	CallLogs(context.Context) (phoneclient.CallLogs, error)
	LineInfo(context.Context) ([]phoneclient.Line, error)
	ConfigGet(context.Context, []string) (map[string]phoneclient.ConfigParam, []string, error)
}

// PolicyPasswordSource resolves the winning Lens policy password for a device.
// Implementations must support concurrent calls.
type PolicyPasswordSource interface {
	LocalAdminPassword(context.Context, lensclient.Device) (Secret, error)
}

// Config contains target and credential settings needed to construct clients.
type Config struct {
	Targets        map[string]string
	Username       string
	Password       Secret
	FromLensPolicy bool
	Timeout        time.Duration
	TLS            phoneclient.TLSConfig
	HTTPEmitter    telemetry.Emitter
	Logger         *slog.Logger
	// NewClient, if supplied, must support concurrent calls.
	NewClient func(phoneclient.Config) (API, error)
}

// Target couples the selected address to its Lens device and phone API.
type Target struct {
	Device  lensclient.Device
	Address string
	API     API
}

// Resolver resolves only Lens-named or operator-configured addresses.
type Resolver struct {
	cfg     Config
	policy  PolicyPasswordSource
	emitter telemetry.Emitter
	logger  *slog.Logger
}

func New(cfg Config, policy PolicyPasswordSource, emitter telemetry.Emitter) (*Resolver, error) {
	if cfg.NewClient == nil {
		cfg.NewClient = func(cfg phoneclient.Config) (API, error) { return phoneclient.New(cfg) }
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Resolver{cfg: cfg, policy: policy, emitter: emitter, logger: logger}, nil
}

const concurrentResolutions = 4

// Resolve probes eligible devices concurrently and returns targets in inventory order.
// A resolver error rejects the whole snapshot, so callers can keep the previous one.
func (r *Resolver) Resolve(ctx context.Context, devices []lensclient.Device) ([]Target, error) {
	jobs := make(chan int, len(devices))
	for i := range devices {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	results := make([]Target, len(devices))
	failures := make([]error, len(devices)+1)
	for range min(concurrentResolutions, len(devices)) {
		wg.Go(func() {
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				results[i], failures[i] = r.resolve(ctx, devices[i])
			}
		})
	}
	wg.Wait()
	failures[len(devices)] = ctx.Err()
	if err := errors.Join(failures...); err != nil {
		return nil, err
	}
	targets := results[:0]
	for _, target := range results {
		if target.Address != "" {
			targets = append(targets, target)
		}
	}
	return targets, nil
}

func (r *Resolver) resolve(ctx context.Context, device lensclient.Device) (Target, error) {
	rawAddress := device.InternalIP
	hasOverride := false
	if override, ok := r.cfg.Targets[device.ID]; ok {
		rawAddress = override
		hasOverride = true
	}
	if !hasOverride && strings.Trim(rawAddress, " ") == "" {
		return Target{}, nil
	}
	baseURL, err := config.ParsePhoneAddress(rawAddress)
	if err != nil {
		if hasOverride {
			return Target{}, fmt.Errorf("phone target %q address: %w", device.ID, err)
		}
		r.logger.Warn("skipping Lens device with invalid phone address",
			"device_id", device.ID,
			"tenant_id", device.TenantID,
			"error", err,
		)
		if emitErr := r.emitUnexpected(ctx, device.ID); emitErr != nil {
			return Target{}, emitErr
		}
		return Target{}, nil
	}
	address := strings.TrimSpace(rawAddress)
	password := r.cfg.Password
	if r.cfg.FromLensPolicy {
		var err error
		if r.policy == nil {
			err = fmt.Errorf("lens policy password source is not configured")
		} else {
			password, err = r.policy.LocalAdminPassword(ctx, device)
			if err == nil && password.empty() {
				err = fmt.Errorf("lens policy password is empty")
			}
		}
		if err != nil {
			password = r.cfg.Password
			if emitErr := r.emitUnexpected(ctx, device.ID); emitErr != nil {
				return Target{}, emitErr
			}
		}
	}
	client, err := r.cfg.NewClient(phoneclient.Config{
		BaseURL:   baseURL.String(),
		DeviceMAC: device.MACAddress,
		Username:  r.cfg.Username,
		Password:  password.reveal(),
		Timeout:   r.cfg.Timeout,
		TLS:       r.cfg.TLS,
		Emitter:   r.httpEmitter(device, address),
	})
	if err != nil {
		return Target{}, err
	}
	state, probeErr := client.Probe(ctx)
	if state == phoneclient.StateUnreachable && probeErr != nil {
		if err := r.emitUnexpected(ctx, device.ID); err != nil {
			return Target{}, err
		}
	}
	return Target{Device: device, Address: address, API: client}, nil
}

func (r *Resolver) httpEmitter(device lensclient.Device, address string) telemetry.Emitter {
	emitter := r.cfg.HTTPEmitter
	if emitter == nil {
		return nil
	}
	if device.TenantID != "" {
		emitter = emitter.WithTenant(device.TenantID)
	}
	return emitter.WithDevice(telemetry.Device{
		ID: device.ID, Name: device.Name, MAC: device.MACAddress,
		Model: device.HardwareModel, IP: address,
	})
}

func (r *Resolver) emitUnexpected(ctx context.Context, deviceID string) error {
	if r.emitter == nil {
		return nil
	}
	if err := r.emitter.Gauge(ctx, semconv.APIUnexpectedName, 1, telemetry.Attr{Key: string(semconv.DeviceIDKey), Value: deviceID}); err != nil {
		return fmt.Errorf("emit phone target api.unexpected: %w", err)
	}
	return nil
}
