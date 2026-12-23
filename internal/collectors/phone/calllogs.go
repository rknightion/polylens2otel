package phone

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/rknightion/polylens2otel/internal/collector"
	"github.com/rknightion/polylens2otel/internal/phoneclient"
	"github.com/rknightion/polylens2otel/internal/telemetry"
	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
)

const (
	callLogsID              = "phone.call_logs"
	callLogWatermarkVersion = 1
	phoneTimezoneParam      = "tcpIpApp.sntp.olsonTimezoneID"
)

// NewCallLogs is the frozen wave-3 collector seam.
func NewCallLogs(targets []Target) collector.Collector {
	stateDir := ""
	interval := 5 * time.Minute
	if len(targets) != 0 {
		stateDir = targets[0].StateDir
		if targets[0].CallLogsInterval > 0 {
			interval = targets[0].CallLogsInterval
		}
	}
	return newCallLogs(targets, stateDir, interval)
}

type callLogsCollector struct {
	targets  []Target
	stateDir string
	interval time.Duration
}

func newCallLogs(targets []Target, stateDir string, interval time.Duration) *callLogsCollector {
	return &callLogsCollector{targets: append([]Target(nil), targets...), stateDir: stateDir, interval: interval}
}

func (*callLogsCollector) ID() string                { return callLogsID }
func (c *callLogsCollector) Interval() time.Duration { return c.interval }

func (c *callLogsCollector) Collect(ctx context.Context, emitter telemetry.Emitter) error {
	for _, target := range c.targets {
		state, err := target.API.Probe(ctx)
		if err != nil || state != phoneclient.StateOK {
			continue
		}
		location, err := phoneLocation(ctx, target.API)
		if err != nil {
			return fmt.Errorf("phone %s call-log timezone: %w", target.Device.ID, err)
		}
		checkpoint, err := c.loadWatermark(target, location)
		if err != nil {
			return fmt.Errorf("load phone %s call-log watermark: %w", target.Device.ID, err)
		}
		savedStartTime := checkpoint.StartTime
		seen := make(map[string]struct{}, len(checkpoint.Keys))
		for _, key := range checkpoint.Keys {
			seen[key] = struct{}{}
		}
		logs, err := target.API.CallLogs(ctx)
		if err != nil {
			return fmt.Errorf("phone %s call logs: %w", target.Device.ID, err)
		}
		deviceEmitter := targetEmitter(emitter, target)
		callsByDirection := make(map[string]float64, 3)
		for _, entry := range callLogEntries(logs) {
			row, start, ok := parseCallLog(entry.raw, location)
			if !ok {
				continue
			}
			key := callLogKey(target.Device.ID, row.StartTime)
			if !callLogIsNew(key, start, savedStartTime, seen) {
				continue
			}
			attrs := []telemetry.Attr{
				{Key: string(semconv.DirectionKey), Value: entry.direction},
				{Key: string(semconv.RemotePartyKey), Value: remoteParty(row)},
				{Key: string(semconv.LineKey), Value: row.LineNumber},
				{Key: string(semconv.DurationSecondsKey), Value: durationSeconds(row.Duration)},
				{Key: string(semconv.DispositionKey), Value: entry.direction},
				{Key: string(semconv.StartedAtKey), Value: row.StartTime},
			}
			if err := deviceEmitter.LogEvent(ctx, semconv.PolyphoneCallRecordEvent, string(entry.raw), start, attrs...); err != nil {
				return fmt.Errorf("emit phone %s call record: %w", target.Device.ID, err)
			}
			callsByDirection[entry.direction]++
			callLogAdvance(&checkpoint, key, start)
			seen[key] = struct{}{}
		}
		for _, direction := range []string{"placed", "received", "missed"} {
			if callsByDirection[direction] == 0 {
				continue
			}
			if err := deviceEmitter.Counter(ctx, semconv.PolyphoneCallsName, callsByDirection[direction], telemetry.Attr{Key: string(semconv.DirectionKey), Value: direction}); err != nil {
				return fmt.Errorf("emit phone %s call metric: %w", target.Device.ID, err)
			}
		}
		if err := c.saveWatermark(target, checkpoint); err != nil {
			return fmt.Errorf("persist phone %s call-log watermark: %w", target.Device.ID, err)
		}
	}
	return nil
}

type callLogEntry struct {
	direction string
	raw       json.RawMessage
}

func callLogEntries(logs phoneclient.CallLogs) []callLogEntry {
	entries := make([]callLogEntry, 0, len(logs.Placed)+len(logs.Received)+len(logs.Missed))
	for _, group := range []struct {
		direction string
		rows      []json.RawMessage
	}{{"placed", logs.Placed}, {"received", logs.Received}, {"missed", logs.Missed}} {
		for _, raw := range group.rows {
			entries = append(entries, callLogEntry{direction: group.direction, raw: raw})
		}
	}
	return entries
}

type callLogRow struct {
	LineNumber        string `json:"LineNumber"`
	StartTime         string `json:"StartTime"`
	RemotePartyName   string `json:"RemotePartyName"`
	RemotePartyNumber string `json:"RemotePartyNumber"`
	Duration          string `json:"Duration"`
}

func phoneLocation(ctx context.Context, api API) (*time.Location, error) {
	params, invalid, err := api.ConfigGet(ctx, []string{phoneTimezoneParam})
	if err != nil {
		return nil, err
	}
	for _, name := range invalid {
		if name == phoneTimezoneParam {
			return nil, fmt.Errorf("unsupported parameter %q", phoneTimezoneParam)
		}
	}
	name := strings.TrimSpace(params[phoneTimezoneParam].Value)
	if name == "" {
		return nil, fmt.Errorf("missing parameter %q", phoneTimezoneParam)
	}
	location, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("load %q: %w", name, err)
	}
	return location, nil
}

func parseCallLog(raw json.RawMessage, location *time.Location) (callLogRow, time.Time, bool) {
	var row callLogRow
	if err := json.Unmarshal(raw, &row); err != nil {
		return callLogRow{}, time.Time{}, false
	}
	start, err := time.ParseInLocation("2006-01-02T15:04:05", row.StartTime, location)
	if err != nil {
		return callLogRow{}, time.Time{}, false
	}
	return row, start, true
}

func remoteParty(row callLogRow) string {
	if row.RemotePartyName != "" {
		return row.RemotePartyName
	}
	return row.RemotePartyNumber
}

func durationSeconds(raw string) string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return "0"
	}
	seconds, err := strconv.ParseUint(fields[0], 10, 64)
	if err != nil {
		return "0"
	}
	return strconv.FormatUint(seconds, 10)
}

type callLogWatermark struct {
	Version   int      `json:"version"`
	StartTime string   `json:"start_time"`
	Keys      []string `json:"keys"`
}

func callLogKey(deviceID, startTime string) string { return deviceID + "\x00" + startTime }

func callLogIsNew(key string, start time.Time, savedStartTime string, seen map[string]struct{}) bool {
	if _, ok := seen[key]; ok {
		return false
	}
	if savedStartTime == "" {
		return true
	}
	checkpoint, err := time.Parse(time.RFC3339Nano, savedStartTime)
	return err != nil || !start.Before(checkpoint)
}

func callLogAdvance(watermark *callLogWatermark, key string, start time.Time) {
	if watermark.StartTime == "" {
		watermark.StartTime, watermark.Keys = start.Format(time.RFC3339Nano), []string{key}
		return
	}
	checkpoint, err := time.Parse(time.RFC3339Nano, watermark.StartTime)
	if err != nil || start.After(checkpoint) {
		watermark.StartTime, watermark.Keys = start.Format(time.RFC3339Nano), []string{key}
		return
	}
	if start.Equal(checkpoint) {
		watermark.Keys = append(watermark.Keys, key)
	}
}

func (c *callLogsCollector) watermarkPath(target Target) string {
	sum := sha256.Sum256([]byte(target.TenantID + "\x00" + target.Device.ID))
	return filepath.Join(c.stateDir, callLogsID, hex.EncodeToString(sum[:])+".json")
}

func (c *callLogsCollector) loadWatermark(target Target, location *time.Location) (callLogWatermark, error) {
	if c.stateDir == "" {
		return callLogWatermark{Version: callLogWatermarkVersion}, nil
	}
	body, err := os.ReadFile(c.watermarkPath(target))
	if errors.Is(err, os.ErrNotExist) {
		return callLogWatermark{Version: callLogWatermarkVersion}, nil
	}
	if err != nil {
		return callLogWatermark{}, err
	}
	var watermark callLogWatermark
	if err := json.Unmarshal(body, &watermark); err != nil {
		return callLogWatermark{}, err
	}
	if watermark.Version == 0 {
		watermark = migrateLegacyCallLogWatermark(watermark, location)
	}
	return watermark, nil
}

func migrateLegacyCallLogWatermark(watermark callLogWatermark, location *time.Location) callLogWatermark {
	watermark.Version = callLogWatermarkVersion
	legacy, err := time.Parse(time.RFC3339Nano, watermark.StartTime)
	if err != nil {
		return watermark
	}
	year, month, day := legacy.Date()
	hour, minute, second := legacy.Clock()
	corrected := time.Date(year, month, day, hour, minute, second, legacy.Nanosecond(), location)
	watermark.StartTime = corrected.Format(time.RFC3339Nano)
	return watermark
}

func (c *callLogsCollector) saveWatermark(target Target, watermark callLogWatermark) error {
	if c.stateDir == "" {
		return nil
	}
	watermark.Version = callLogWatermarkVersion
	dir := filepath.Dir(c.watermarkPath(target))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	body, err := json.Marshal(watermark)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".watermark-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(body); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if err := tmp.Chmod(0o600); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, c.watermarkPath(target))
}
