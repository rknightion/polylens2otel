package lens

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/rknightion/polylens2otel/internal/collector"
	"github.com/rknightion/polylens2otel/internal/config"
	"github.com/rknightion/polylens2otel/internal/lensclient"
	"github.com/rknightion/polylens2otel/internal/telemetry"
	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
)

const (
	serviceName   = "lens"
	devicesID     = "lens.devices"
	activeCallsID = "lens.active_calls"
	firmwareID    = "lens.firmware"
)

var errClientUnavailable = errors.New("lens collector requires the lens service")

type client interface {
	Devices(context.Context, string) ([]lensclient.Device, error)
	ActiveCalls(context.Context, string) ([]lensclient.Call, error)
	LatestFirmware(context.Context, string) (lensclient.Firmware, error)
}

type tenantClient interface {
	Tenants(context.Context) ([]lensclient.Tenant, error)
}

type deviceTenant struct {
	tenantID string
	device   lensclient.Device
}

type baseCollector struct {
	id         string
	interval   time.Duration
	client     client
	tenantIDs  []string
	maxDevices int
}

func (c baseCollector) ID() string              { return c.id }
func (c baseCollector) Interval() time.Duration { return c.interval }

type devicesCollector struct {
	baseCollector
	now func() time.Time
}

type activeDeviceKey struct {
	tenantID string
	deviceID string
}

type activeCallSeries struct {
	tenantID string
	device   telemetry.Device
	state    string
}

type activeCallsCollector struct {
	baseCollector
	mu     sync.Mutex
	active map[activeDeviceKey]map[activeCallSeries]struct{}
}
type firmwareCollector struct{ baseCollector }

// Register adds the polling Lens collectors to the registry.
func Register(d collector.Deps) {
	if d.Registry == nil {
		return
	}
	c, _ := d.Service(serviceName).(client)
	if c == nil {
		return
	}
	cfg := collectorConfig(d.Config)
	d.Registry.Register(&devicesCollector{baseCollector: baseCollector{
		id: devicesID, interval: cfg.LensDevices, client: c, tenantIDs: cfg.Tenants, maxDevices: cfg.MaxDevices,
	}, now: time.Now})
	d.Registry.Register(&activeCallsCollector{baseCollector: baseCollector{
		id: activeCallsID, interval: cfg.LensActiveCalls, client: c, tenantIDs: cfg.Tenants, maxDevices: cfg.MaxDevices,
	}})
	d.Registry.Register(&firmwareCollector{baseCollector: baseCollector{
		id: firmwareID, interval: cfg.LensFirmware, client: c, tenantIDs: cfg.Tenants, maxDevices: cfg.MaxDevices,
	}})
}

type lensCollectorConfig struct {
	Tenants                                    []string
	LensDevices, LensActiveCalls, LensFirmware time.Duration
	MaxDevices                                 int
}

func collectorConfig(cfg *config.Config) lensCollectorConfig {
	if cfg == nil {
		return lensCollectorConfig{LensDevices: time.Minute, LensActiveCalls: time.Minute, LensFirmware: 24 * time.Hour, MaxDevices: 1}
	}
	return lensCollectorConfig{
		Tenants:         append([]string(nil), cfg.Lens.Tenants...),
		LensDevices:     cfg.Collectors.LensDevices,
		LensActiveCalls: cfg.Collectors.LensActiveCalls,
		LensFirmware:    cfg.Collectors.LensFirmware,
		MaxDevices:      cfg.Cardinality.MaxDevices,
	}
}

func (c *devicesCollector) Collect(ctx context.Context, emitter telemetry.Emitter) error {
	devices, err := c.devices(ctx, emitter)
	if err != nil {
		return err
	}
	for _, entry := range devices {
		deviceEmitter := withDevice(emitter.WithTenant(entry.tenantID), entry.device)
		connected := 0.0
		if entry.device.Connected {
			connected = 1
		}
		if err := deviceEmitter.Gauge(ctx, semconv.PolylensDeviceConnectedName, connected); err != nil {
			return err
		}
		if err := c.emitAge(ctx, deviceEmitter, semconv.PolylensDeviceLastDetectedSecondsName, entry.device.LastDetected); err != nil {
			return err
		}
		if err := c.emitAge(ctx, deviceEmitter, semconv.PolylensDeviceLastConfigRequestSecondsName, entry.device.LastConfigRequestDate); err != nil {
			return err
		}
		if err := deviceEmitter.Gauge(ctx, semconv.PolylensDeviceFirmwareInfoName, 1,
			telemetry.Attr{Key: string(semconv.VersionKey), Value: entry.device.SoftwareVersion},
			telemetry.Attr{Key: string(semconv.BuildKey), Value: entry.device.SoftwareBuild},
		); err != nil {
			return err
		}
	}
	return nil
}

func (c *devicesCollector) emitAge(ctx context.Context, emitter telemetry.Emitter, metricName, timestamp string) error {
	observed, err := time.Parse(time.RFC3339Nano, timestamp)
	if err != nil {
		return nil
	}
	age := c.now().Sub(observed).Seconds()
	if age < 0 {
		age = 0
	}
	return emitter.Gauge(ctx, metricName, age)
}

func (c *activeCallsCollector) Collect(ctx context.Context, emitter telemetry.Emitter) error {
	devices, err := c.devices(ctx, emitter)
	if err != nil {
		return err
	}
	seenDevices := make(map[activeDeviceKey]struct{}, len(devices))
	for _, entry := range devices {
		calls, err := c.client.ActiveCalls(ctx, entry.device.ID)
		if err != nil {
			return fmt.Errorf("list active calls for device %s: %w", entry.device.ID, err)
		}
		key := activeDeviceKey{tenantID: entry.tenantID, deviceID: entry.device.ID}
		seenDevices[key] = struct{}{}

		byState := make(map[string]float64)
		for _, call := range calls {
			byState[call.State]++
		}
		dev := deviceSeriesAttributes(entry.device)
		current := make(map[activeCallSeries]float64, len(byState))
		states := make([]string, 0, len(byState))
		for state, count := range byState {
			current[activeCallSeries{tenantID: entry.tenantID, device: dev, state: state}] = count
			states = append(states, state)
		}
		slices.Sort(states)

		prev := c.snapshotDevice(key)
		next := maps.Clone(prev)
		if next == nil && len(current) > 0 {
			next = make(map[activeCallSeries]struct{}, len(current))
		}
		deviceEmitter := withDevice(emitter.WithTenant(entry.tenantID), entry.device)
		for _, state := range states {
			s := activeCallSeries{tenantID: entry.tenantID, device: dev, state: state}
			if err := deviceEmitter.Gauge(ctx, semconv.PolylensDeviceActiveCallsName, current[s], telemetry.Attr{Key: string(semconv.StateKey), Value: state}); err != nil {
				c.storeDevice(key, next)
				return err
			}
			next[s] = struct{}{}
		}
		for _, s := range sortedSeries(prev) {
			if _, stillActive := current[s]; stillActive {
				continue
			}
			if err := emitter.WithTenant(s.tenantID).WithDevice(s.device).Gauge(ctx, semconv.PolylensDeviceActiveCallsName, 0, telemetry.Attr{Key: string(semconv.StateKey), Value: s.state}); err != nil {
				c.storeDevice(key, next)
				return err
			}
			delete(next, s)
		}
		c.storeDevice(key, next)
	}

	for _, key := range c.missingDevices(seenDevices) {
		prev := c.snapshotDevice(key)
		next := maps.Clone(prev)
		for _, s := range sortedSeries(prev) {
			if err := emitter.WithTenant(s.tenantID).WithDevice(s.device).Gauge(ctx, semconv.PolylensDeviceActiveCallsName, 0, telemetry.Attr{Key: string(semconv.StateKey), Value: s.state}); err != nil {
				c.storeDevice(key, next)
				return err
			}
			delete(next, s)
		}
		c.storeDevice(key, next)
	}
	return nil
}

func (c *activeCallsCollector) snapshotDevice(key activeDeviceKey) map[activeCallSeries]struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.active[key])
}

func (c *activeCallsCollector) storeDevice(key activeDeviceKey, states map[activeCallSeries]struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(states) == 0 {
		delete(c.active, key)
		return
	}
	if c.active == nil {
		c.active = make(map[activeDeviceKey]map[activeCallSeries]struct{})
	}
	c.active[key] = states
}

func (c *activeCallsCollector) missingDevices(seen map[activeDeviceKey]struct{}) []activeDeviceKey {
	c.mu.Lock()
	defer c.mu.Unlock()
	missing := make([]activeDeviceKey, 0)
	for key := range c.active {
		if _, ok := seen[key]; !ok {
			missing = append(missing, key)
		}
	}
	slices.SortFunc(missing, func(a, b activeDeviceKey) int {
		if order := cmp.Compare(a.tenantID, b.tenantID); order != 0 {
			return order
		}
		return cmp.Compare(a.deviceID, b.deviceID)
	})
	return missing
}

func sortedSeries(series map[activeCallSeries]struct{}) []activeCallSeries {
	out := make([]activeCallSeries, 0, len(series))
	for s := range series {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b activeCallSeries) int {
		if order := cmp.Compare(a.state, b.state); order != 0 {
			return order
		}
		if order := cmp.Compare(a.device.Site, b.device.Site); order != 0 {
			return order
		}
		if order := cmp.Compare(a.device.Model, b.device.Model); order != 0 {
			return order
		}
		return cmp.Compare(a.device.Name, b.device.Name)
	})
	return out
}

func (c *firmwareCollector) Collect(ctx context.Context, emitter telemetry.Emitter) error {
	devices, err := c.devices(ctx, emitter)
	if err != nil {
		return err
	}
	versions := make(map[string]string)
	for _, entry := range devices {
		productID := entry.device.ProductID
		version, ok := versions[productID]
		if !ok {
			firmware, err := c.client.LatestFirmware(ctx, productID)
			if err != nil {
				return fmt.Errorf("get latest firmware for device %s: %w", entry.device.ID, err)
			}
			version = firmware.Version
			versions[productID] = version
		}
		current := 0.0
		if entry.device.SoftwareVersion == version {
			current = 1
		}
		if err := withDevice(emitter.WithTenant(entry.tenantID), entry.device).Gauge(ctx, semconv.PolylensDeviceFirmwareCurrentName, current); err != nil {
			return err
		}
	}
	return nil
}

func (c baseCollector) devices(ctx context.Context, emitter telemetry.Emitter) ([]deviceTenant, error) {
	if c.client == nil {
		return nil, errClientUnavailable
	}
	tenantIDs, err := c.resolveTenants(ctx)
	if err != nil {
		return nil, err
	}
	devices := make([]deviceTenant, 0)
	for _, tenantID := range tenantIDs {
		found, err := c.client.Devices(ctx, tenantID)
		if err != nil {
			return nil, fmt.Errorf("list devices for tenant %s: %w", tenantID, err)
		}
		for _, device := range found {
			devices = append(devices, deviceTenant{tenantID: tenantID, device: device})
		}
	}
	if len(devices) > c.maxDevices {
		if err := emitter.Gauge(ctx, semconv.APIUnexpectedName, 1, telemetry.Attr{Key: string(semconv.SourceKey), Value: "lens"}); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("lens device count %d exceeds cardinality.max_devices %d", len(devices), c.maxDevices)
	}
	return devices, nil
}

func (c baseCollector) resolveTenants(ctx context.Context) ([]string, error) {
	if len(c.tenantIDs) > 0 {
		return c.tenantIDs, nil
	}
	tenantLookup, ok := c.client.(tenantClient)
	if !ok {
		return nil, errors.New("lens tenant discovery requires a client with Tenants")
	}
	tenants, err := tenantLookup.Tenants(ctx)
	if err != nil {
		return nil, fmt.Errorf("list Lens tenants: %w", err)
	}
	ids := make([]string, 0, len(tenants))
	for _, tenant := range tenants {
		ids = append(ids, tenant.ID)
	}
	return config.NormalizeTenantIDs(ids), nil
}

func deviceSeriesAttributes(device lensclient.Device) telemetry.Device {
	site := ""
	if device.Site != nil {
		site = device.Site.Name
	}
	return telemetry.Device{
		ID: device.ID, Name: device.Name, MAC: device.MACAddress, Model: device.HardwareModel, Site: site,
	}
}

func withDevice(emitter telemetry.Emitter, device lensclient.Device) telemetry.Emitter {
	d := deviceSeriesAttributes(device)
	d.IP = device.InternalIP
	return emitter.WithDevice(d)
}
