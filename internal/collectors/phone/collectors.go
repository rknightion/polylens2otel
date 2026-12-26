// Package phone collects the read-only phone management signals.
package phone

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rknightion/polylens2otel/internal/collector"
	"github.com/rknightion/polylens2otel/internal/phoneclient"
	"github.com/rknightion/polylens2otel/internal/telemetry"
	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
)

const (
	StatusID = "phone.status"
	LinesID  = "phone.lines"
	ConfigID = "phone.config"
)

var apiStates = []phoneclient.State{
	phoneclient.StateOK,
	phoneclient.StateAPIDisabled,
	phoneclient.StateAuthFailed,
	phoneclient.StateUnreachable,
}

// ConfigAllowlist is the narrow set of configuration sources that identifies
// provisioning drift without exposing the phone's complete configuration.
var ConfigAllowlist = []string{
	"reg.1.address",
	"reg.2.address",
	"reg.1.label",
	"device.syslog.serverName",
	"tcpIpApp.sntp.address",
	"softkey.1.enable",
}

// API is the read-only subset of the phone client used by these collectors.
type API interface {
	Probe(context.Context) (phoneclient.State, error)
	NetworkStats(context.Context) (phoneclient.NetworkStats, error)
	NetworkInfo(context.Context) (phoneclient.NetworkInfo, error)
	CallLogs(context.Context) (phoneclient.CallLogs, error)
	LineInfo(context.Context) ([]phoneclient.Line, error)
	ConfigGet(context.Context, []string) (map[string]phoneclient.ConfigParam, []string, error)
}

// Target couples an already identity-checked phone API client to the Lens
// device resource attributes stamped at the emitter boundary.
type Target struct {
	TenantID            string
	Device              telemetry.Device
	API                 API
	StateDir            string
	CallLogsInterval    time.Duration
	NetworkInfoInterval time.Duration
}

type targetKey struct{ tenant, device string }

func (target Target) key() targetKey { return targetKey{target.TenantID, target.Device.ID} }

func targetEmitter(emitter telemetry.Emitter, target Target) telemetry.Emitter {
	return target.tenantEmitter(emitter).WithDevice(target.Device)
}

func (target Target) tenantEmitter(emitter telemetry.Emitter) telemetry.Emitter {
	if target.TenantID != "" {
		return emitter.WithTenant(target.TenantID)
	}
	return emitter
}

func probe(ctx context.Context, emitter telemetry.Emitter, id string, target Target) phoneclient.State {
	state, err := target.API.Probe(ctx)
	if err != nil {
		collector.RecordError(ctx, target.tenantEmitter(emitter), id, err)
		return phoneclient.StateUnreachable
	}
	if ctx.Err() != nil {
		return phoneclient.StateUnreachable
	}
	return state
}

// The scheduler logs returned errors. Keep request details out of the message
// while retaining each cause for error classification.
type readFailure struct {
	operation string
	cause     error
}

func (e readFailure) Error() string { return "phone " + e.operation + " read failed" }
func (e readFailure) Unwrap() error { return e.cause }

const concurrentPolls = 4

// One handset's failure does not prevent other handsets from being polled.
// Group duplicate identities so their packet deltas and watermarks stay serial.
func collectTargets(ctx context.Context, targets []Target, collect func(int) error) error {
	groupIndex := make(map[targetKey]int, len(targets))
	var groups [][]int
	for i, target := range targets {
		key := target.key()
		g, ok := groupIndex[key]
		if !ok {
			g = len(groups)
			groupIndex[key] = g
			groups = append(groups, nil)
		}
		groups[g] = append(groups[g], i)
	}
	jobs := make(chan []int, len(groups))
	for _, group := range groups {
		jobs <- group
	}
	close(jobs)

	var wg sync.WaitGroup
	failures := make([]error, len(targets)+1)
	panics := make([]any, min(concurrentPolls, len(groups)))
	for i := range panics {
		wg.Go(func() {
			// Preserve the scheduler's panic recovery across the worker boundary.
			defer func() { panics[i] = recover() }()
			for group := range jobs {
				for _, index := range group {
					if ctx.Err() != nil {
						return
					}
					failures[index] = collect(index)
				}
			}
		})
	}
	wg.Wait()
	for _, value := range panics {
		if value != nil {
			panic(value)
		}
	}
	failures[len(targets)] = ctx.Err()
	return errors.Join(failures...)
}

type packetCounts struct{ rx, tx uint64 }

type statusCollector struct {
	targets  *TargetSet
	interval time.Duration
	// The scheduler runs only one status collection at a time. An address
	// change must not reset a handset's packet counters.
	packets map[targetKey]*packetCounts
}

func NewStatus(targets []Target, interval time.Duration) collector.Collector {
	return &statusCollector{targets: NewTargetSet(targets), interval: interval}
}
func (*statusCollector) ID() string                { return StatusID }
func (c *statusCollector) Interval() time.Duration { return c.interval }
func (c *statusCollector) Collect(ctx context.Context, emitter telemetry.Emitter) error {
	targets := c.targets.snapshot()
	packets := make(map[targetKey]*packetCounts, len(targets))
	for _, target := range targets {
		key := target.key()
		if packets[key] == nil {
			packets[key] = c.packets[key]
			if packets[key] == nil {
				packets[key] = new(packetCounts)
			}
		}
	}
	c.packets = packets
	return collectTargets(ctx, targets, func(i int) error {
		target := targets[i]
		state := probe(ctx, emitter, StatusID, target)
		if ctx.Err() != nil {
			return nil
		}
		if !validState(state) {
			state = phoneclient.StateUnreachable
		}
		deviceEmitter := targetEmitter(emitter, target)
		for _, candidate := range apiStates {
			value := 0.0
			if candidate == state {
				value = 1
			}
			if err := emitGauge(ctx, deviceEmitter, semconv.PolyphoneAPIStateName, value, telemetry.Attr{Key: string(semconv.StateKey), Value: string(candidate)}); err != nil {
				return err
			}
		}
		if state != phoneclient.StateOK || ctx.Err() != nil {
			return nil
		}
		stats, err := target.API.NetworkStats(ctx)
		if err != nil {
			return readFailure{"network stats", err}
		}
		uptime, err := parseUptime(stats.UpTime)
		if err != nil {
			return fmt.Errorf("phone %s network uptime: %w", target.Device.ID, err)
		}
		rx, err := parseCounter(stats.RxPackets)
		if err != nil {
			return fmt.Errorf("phone %s received packet count: %w", target.Device.ID, err)
		}
		tx, err := parseCounter(stats.TxPackets)
		if err != nil {
			return fmt.Errorf("phone %s transmitted packet count: %w", target.Device.ID, err)
		}
		if err := emitGauge(ctx, deviceEmitter, semconv.PolyphoneUptimeSecondsName, uptime); err != nil {
			return err
		}
		counts := packets[target.key()]
		if err := deviceEmitter.Counter(ctx, semconv.PolyphoneNetworkPacketsName, packetDelta(counts.rx, rx), telemetry.Attr{Key: string(semconv.DirectionKey), Value: "rx"}); err != nil {
			return err
		}
		counts.rx = rx
		if err := deviceEmitter.Counter(ctx, semconv.PolyphoneNetworkPacketsName, packetDelta(counts.tx, tx), telemetry.Attr{Key: string(semconv.DirectionKey), Value: "tx"}); err != nil {
			return err
		}
		counts.tx = tx
		return nil
	})
}

type linesCollector struct {
	targets  *TargetSet
	interval time.Duration
}

func NewLines(targets []Target, interval time.Duration) collector.Collector {
	return linesCollector{targets: NewTargetSet(targets), interval: interval}
}
func (linesCollector) ID() string                { return LinesID }
func (c linesCollector) Interval() time.Duration { return c.interval }
func (c linesCollector) Collect(ctx context.Context, emitter telemetry.Emitter) error {
	targets := c.targets.snapshot()
	return collectTargets(ctx, targets, func(i int) error {
		target := targets[i]
		if probe(ctx, emitter, LinesID, target) != phoneclient.StateOK {
			return nil
		}
		lines, err := target.API.LineInfo(ctx)
		if err != nil {
			return readFailure{"line info", err}
		}
		lines = uniqueLines(lines)
		deviceEmitter := targetEmitter(emitter, target)
		if err := emitGauge(ctx, deviceEmitter, semconv.PolyphoneLinesTotalName, float64(len(lines))); err != nil {
			return err
		}
		for _, line := range lines {
			registered := 0.0
			if strings.EqualFold(line.RegistrationStatus, "registered") {
				registered = 1
			}
			if err := emitGauge(ctx, deviceEmitter, semconv.PolyphoneLineRegisteredName, registered,
				telemetry.Attr{Key: string(semconv.LineKey), Value: line.LineNumber},
				telemetry.Attr{Key: string(semconv.LabelKey), Value: line.Label},
				telemetry.Attr{Key: string(semconv.SIPAddressKey), Value: line.SIPAddress},
			); err != nil {
				return err
			}
		}
		return nil
	})
}

// uniqueLines collapses the API's duplicate records for a single registration.
// A line number identifies the logical registration; missing line numbers are
// retained because they cannot safely be associated with another record.
func uniqueLines(lines []phoneclient.Line) []phoneclient.Line {
	seen := make(map[string]struct{}, len(lines))
	unique := make([]phoneclient.Line, 0, len(lines))
	for _, line := range lines {
		if line.LineNumber == "" {
			unique = append(unique, line)
			continue
		}
		if _, ok := seen[line.LineNumber]; ok {
			continue
		}
		seen[line.LineNumber] = struct{}{}
		unique = append(unique, line)
	}
	return unique
}

type configCollector struct {
	targets  *TargetSet
	params   []string
	interval time.Duration
}

func NewConfig(targets []Target, params []string, interval time.Duration) collector.Collector {
	return newConfig(NewTargetSet(targets), params, interval)
}

func newConfig(targets *TargetSet, params []string, interval time.Duration) configCollector {
	return configCollector{targets: targets, params: append([]string(nil), params...), interval: interval}
}

func (configCollector) ID() string                { return ConfigID }
func (c configCollector) Interval() time.Duration { return c.interval }
func (c configCollector) Collect(ctx context.Context, emitter telemetry.Emitter) error {
	targets := c.targets.snapshot()
	return collectTargets(ctx, targets, func(i int) error {
		target := targets[i]
		if probe(ctx, emitter, ConfigID, target) != phoneclient.StateOK {
			return nil
		}
		params, invalid, err := target.API.ConfigGet(ctx, c.params)
		if err != nil {
			return readFailure{"config get", err}
		}
		if len(invalid) != 0 {
			return fmt.Errorf("phone %s config get invalid parameters: %s", target.Device.ID, strings.Join(invalid, ", "))
		}
		deviceEmitter := targetEmitter(emitter, target)
		for _, name := range c.params {
			param, ok := params[name]
			if !ok {
				return fmt.Errorf("phone %s config get omitted parameter %q", target.Device.ID, name)
			}
			if err := emitGauge(ctx, deviceEmitter, semconv.PolyphoneConfigParamSourceName, 1,
				telemetry.Attr{Key: string(semconv.ParamKey), Value: name},
				telemetry.Attr{Key: string(semconv.SourceKey), Value: param.Source},
			); err != nil {
				return err
			}
		}
		return nil
	})
}

func validState(state phoneclient.State) bool {
	switch state {
	case phoneclient.StateOK, phoneclient.StateAPIDisabled, phoneclient.StateAuthFailed, phoneclient.StateUnreachable:
		return true
	default:
		return false
	}
}

func emitGauge(ctx context.Context, emitter telemetry.Emitter, name string, value float64, attrs ...telemetry.Attr) error {
	return emitter.Gauge(ctx, name, value, attrs...)
}

func parseCounter(raw string) (uint64, error) {
	value, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse unsigned counter %q: %w", raw, err)
	}
	return value, nil
}

func packetDelta(previous, current uint64) float64 {
	if current < previous {
		// The handset reset; count the packets observed since the reset.
		return float64(current)
	}
	return float64(current - previous)
}

func parseUptime(raw string) (float64, error) {
	fields := strings.Fields(strings.ToLower(raw))
	if len(fields) != 3 || (fields[1] != "day" && fields[1] != "days") {
		return 0, fmt.Errorf("parse uptime %q", raw)
	}
	days, err := strconv.ParseUint(fields[0], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse uptime days %q: %w", fields[0], err)
	}
	clock := strings.Split(fields[2], ":")
	if len(clock) != 3 {
		return 0, fmt.Errorf("parse uptime clock %q", fields[2])
	}
	hours, err := strconv.ParseUint(clock[0], 10, 64)
	if err != nil || hours > 23 {
		return 0, fmt.Errorf("parse uptime hours %q", clock[0])
	}
	minutes, err := strconv.ParseUint(clock[1], 10, 64)
	if err != nil || minutes > 59 {
		return 0, fmt.Errorf("parse uptime minutes %q", clock[1])
	}
	seconds, err := strconv.ParseUint(clock[2], 10, 64)
	if err != nil || seconds > 59 {
		return 0, fmt.Errorf("parse uptime seconds %q", clock[2])
	}
	return float64(days*86400 + hours*3600 + minutes*60 + seconds), nil
}
