package telemetry

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
)

func TestSemconvMatchesPublishedSignalContract(t *testing.T) {
	t.Parallel()

	// Pin every emitted metric name so Weaver codegen never alters published series names.
	gotMetrics := []string{
		semconv.IoM7kniExporterCollectorLastSuccessTimestampName,
		semconv.IoM7kniExporterCollectorDurationName,
		semconv.IoM7kniExporterCollectorErrorsName,
		semconv.PolylensDeviceConnectedName,
		semconv.PolylensDeviceLastDetectedSecondsName,
		semconv.PolylensDeviceLastConfigRequestSecondsName,
		semconv.PolylensDeviceFirmwareInfoName,
		semconv.PolylensDeviceFirmwareCurrentName,
		semconv.PolylensDeviceActiveCallsName,
		semconv.PolylensStreamConnectedName,
		semconv.PolyphoneUptimeSecondsName,
		semconv.PolyphoneNetworkPacketsName,
		semconv.PolyphoneLineRegisteredName,
		semconv.PolyphoneLinesTotalName,
		semconv.PolyphoneConfigParamSourceName,
		semconv.PolyphoneAPIStateName,
		semconv.PolyphoneNetworkInfoName,
		semconv.PolyphoneCallsName,
		semconv.BuildInfoName,
		semconv.CollectorAvailabilityName,
		semconv.CollectorExpectedIntervalName,
		semconv.HTTPClientRequestDurationName,
		semconv.HTTP4xxName,
		semconv.HTTP5xxName,
		semconv.APIUnexpectedName,
		semconv.AuthTokenRefreshName,
		semconv.AuthTokenExpiresSecondsName,
		semconv.StreamReconnectsName,
		semconv.StreamMessagesName,
		semconv.StreamLastMessageSecondsName,
		semconv.IngestEmittedPointsName,
		semconv.IngestSourceRecordsName,
		semconv.CheckpointPersistErrorsName,
	}
	wantMetrics := []string{
		"io.m7kni.exporter.collector.last_success.timestamp",
		"io.m7kni.exporter.collector.duration",
		"io.m7kni.exporter.collector.errors",
		"polylens.device.connected",
		"polylens.device.last_detected_seconds",
		"polylens.device.last_config_request_seconds",
		"polylens.device.firmware_info",
		"polylens.device.firmware_current",
		"polylens.device.active_calls",
		"polylens.stream.connected",
		"polyphone.uptime_seconds",
		"polyphone.network.packets",
		"polyphone.line.registered",
		"polyphone.lines_total",
		"polyphone.config_param_source",
		"polyphone.api_state",
		"polyphone.network.info",
		"polyphone.calls",
		"polylens2otel.build_info",
		"polylens2otel.collector.availability",
		"polylens2otel.collector.expected_interval",
		"polylens2otel.http.client.request.duration",
		"polylens2otel.http_4xx",
		"polylens2otel.http_5xx",
		"polylens2otel.api.unexpected",
		"polylens2otel.auth.token.refresh",
		"polylens2otel.auth.token.expires_seconds",
		"polylens2otel.stream.reconnects",
		"polylens2otel.stream.messages",
		"polylens2otel.stream.last_message_seconds",
		"polylens2otel.ingest.emitted_points",
		"polylens2otel.ingest.source_records",
		"polylens2otel.checkpoint.persist.errors",
	}
	if !reflect.DeepEqual(gotMetrics, wantMetrics) {
		t.Fatalf("emitted metric names drifted:\ngot:  %v\nwant: %v", gotMetrics, wantMetrics)
	}

	gotAttrs := []string{
		string(semconv.DeviceIDKey),
		string(semconv.DeviceNameKey),
		string(semconv.DeviceMACKey),
		string(semconv.DeviceModelKey),
		string(semconv.SiteNameKey),
		string(semconv.TenantIDKey),
		string(semconv.NetHostIPKey),
		string(semconv.VersionKey),
		string(semconv.CommitKey),
		string(semconv.DateKey),
		string(semconv.BuildKey),
		string(semconv.BuildDateKey),
		string(semconv.StateKey),
		string(semconv.LineKey),
		string(semconv.LabelKey),
		string(semconv.SIPAddressKey),
		string(semconv.DirectionKey),
		string(semconv.DHCPEnabledKey),
		string(semconv.DHCPServerKey),
		string(semconv.DefaultGatewayKey),
		string(semconv.SubnetMaskKey),
		string(semconv.BootServerOptionKey),
		string(semconv.RemotePartyKey),
		string(semconv.DispositionKey),
		string(semconv.StartedAtKey),
		string(semconv.ParamKey),
		string(semconv.SourceKey),
		string(semconv.IoM7kniExporterCollectorNameKey),
		string(semconv.EventNameKey),
		string(semconv.ServiceNameKey),
		string(semconv.DurationSecondsKey),
	}
	wantAttrs := []string{
		"device.id",
		"device.name",
		"device.mac",
		"device.model",
		"site.name",
		"tenant.id",
		"net.host.ip",
		"version",
		"commit",
		"date",
		"build",
		"build.date",
		"state",
		"line",
		"label",
		"sip_address",
		"direction",
		"dhcp_enabled",
		"dhcp_server",
		"default_gateway",
		"subnet_mask",
		"boot_server_option",
		"remote_party",
		"disposition",
		"started_at",
		"param",
		"source",
		"io.m7kni.exporter.collector.name",
		"event.name",
		"service.name",
		"duration_seconds",
	}
	if !reflect.DeepEqual(gotAttrs, wantAttrs) {
		t.Fatalf("emitted attribute keys drifted:\ngot:  %v\nwant: %v", gotAttrs, wantAttrs)
	}

	gotEvents := []string{
		semconv.PolylensCDREvent,
		semconv.PolyphoneCallRecordEvent,
		semconv.StartupEvent,
	}
	wantEvents := []string{
		"polylens.cdr",
		"polyphone.call_record",
		"polylens2otel.startup",
	}
	if !reflect.DeepEqual(gotEvents, wantEvents) {
		t.Fatalf("emitted event names drifted:\ngot:  %v\nwant: %v", gotEvents, wantEvents)
	}

	gotSpans := []string{
		semconv.CollectorLensActiveCallsSpan,
		semconv.CollectorLensCDRSpan,
		semconv.CollectorLensDevicesSpan,
		semconv.CollectorLensFirmwareSpan,
		semconv.CollectorPhoneCallLogsSpan,
		semconv.CollectorPhoneConfigSpan,
		semconv.CollectorPhoneLinesSpan,
		semconv.CollectorPhoneNetworkInfoSpan,
		semconv.CollectorPhoneStatusSpan,
		semconv.CollectorSelfobsInternalSpan,
		semconv.HTTPClientRequestSpan,
	}
	wantSpans := []string{
		"collector.lens.active_calls",
		"collector.lens.cdr",
		"collector.lens.devices",
		"collector.lens.firmware",
		"collector.phone.call_logs",
		"collector.phone.config",
		"collector.phone.lines",
		"collector.phone.network_info",
		"collector.phone.status",
		"collector.selfobs.internal",
		"http.client.request",
	}
	if !reflect.DeepEqual(gotSpans, wantSpans) {
		t.Fatalf("emitted span names drifted:\ngot:  %v\nwant: %v", gotSpans, wantSpans)
	}
}

func TestSemconvMatchesSignalCatalogAndRegistry(t *testing.T) {
	t.Parallel()

	root := filepath.Join("..", "..")
	catalogBytes, err := os.ReadFile(filepath.Join(root, "spec", "signal-catalog.json"))
	if err != nil {
		t.Fatalf("read signal catalog: %v", err)
	}
	var catalog struct {
		Metrics []struct {
			Name string `json:"name"`
		} `json:"metrics"`
		Logs []struct {
			EventName string `json:"event_name"`
		} `json:"logs"`
		Traces []struct {
			SpanName string `json:"span_name"`
		} `json:"traces"`
	}
	if err := json.Unmarshal(catalogBytes, &catalog); err != nil {
		t.Fatalf("decode signal catalog: %v", err)
	}

	semconvDir := filepath.Join(root, "internal", "telemetry", "semconv")
	generatedMetrics := parseSemconvConsts(t, filepath.Join(semconvDir, "metrics.go"), regexp.MustCompile(`Name$`))
	generatedAttrs := parseSemconvConsts(t, filepath.Join(semconvDir, "attributes.go"), regexp.MustCompile(`Key$`))
	generatedSpans := parseSemconvConsts(t, filepath.Join(semconvDir, "spans.go"), regexp.MustCompile(`Span$`))
	generatedEvents := parseSemconvConsts(t, filepath.Join(semconvDir, "events.go"), regexp.MustCompile(`Event$`))

	var catalogMetricNames []string
	for _, m := range catalog.Metrics {
		catalogMetricNames = append(catalogMetricNames, m.Name)
	}
	sort.Strings(catalogMetricNames)
	if !reflect.DeepEqual(generatedMetrics, catalogMetricNames) {
		t.Fatalf("generated metrics != signal-catalog.json:\ngenerated: %v\ncatalog:   %v", generatedMetrics, catalogMetricNames)
	}

	generatedEventSet := make(map[string]struct{}, len(generatedEvents))
	for _, ev := range generatedEvents {
		generatedEventSet[ev] = struct{}{}
	}
	for _, l := range catalog.Logs {
		if _, ok := generatedEventSet[l.EventName]; !ok {
			t.Errorf("catalog log event %q missing from semconv/events.go", l.EventName)
		}
	}

	for _, tr := range catalog.Traces {
		re, err := regexp.Compile("^" + tr.SpanName + "$")
		if err != nil {
			t.Fatalf("compile catalog trace regex %q: %v", tr.SpanName, err)
		}
		matched := false
		for _, sp := range generatedSpans {
			if re.MatchString(sp) {
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("catalog trace pattern %q matched no span in semconv/spans.go", tr.SpanName)
		}
	}

	registryDir := filepath.Join(root, "telemetry", "registry")
	// shared.yaml imports the names every exporter uses; its one attribute group holds only the
	// collector name.
	shared := filepath.Join(registryDir, "shared.yaml")
	sharedMetrics := parseYAMLValues(t, shared, regexp.MustCompile(`^\s*-\s*(io\.m7kni\.[A-Za-z0-9_.]+)\s*$`), "")
	wantRegistryAttrs := append(parseYAMLValues(t, filepath.Join(registryDir, "attributes.yaml"), regexp.MustCompile(`^\s*-\s*id:\s*([A-Za-z0-9_.]+)\s*$`), "registry."), "io.m7kni.exporter.collector.name")
	sort.Strings(wantRegistryAttrs)
	assertSameStringSet(t, "attributes", generatedAttrs, wantRegistryAttrs)
	wantRegistryMetrics := append(parseYAMLValues(t, filepath.Join(registryDir, "metrics.yaml"), regexp.MustCompile(`^\s*metric_name:\s*([A-Za-z0-9_.]+)\s*$`), ""), sharedMetrics...)
	sort.Strings(wantRegistryMetrics)
	assertSameStringSet(t, "metrics", generatedMetrics, wantRegistryMetrics)
	assertSameStringSet(t, "spans", generatedSpans, parseYAMLValues(t, filepath.Join(registryDir, "spans.yaml"), regexp.MustCompile(`^\s*-\s*id:\s*span\.([A-Za-z0-9_.]+)\s*$`), ""))
	assertSameStringSet(t, "events", generatedEvents, parseYAMLValues(t, filepath.Join(registryDir, "events.yaml"), regexp.MustCompile(`^\s*name:\s*([A-Za-z0-9_.]+)\s*$`), ""))
}

func parseSemconvConsts(t *testing.T, path string, nameSuffix *regexp.Regexp) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	var values []string
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, ident := range vs.Names {
				if !nameSuffix.MatchString(ident.Name) || i >= len(vs.Values) {
					continue
				}
				switch expr := vs.Values[i].(type) {
				case *ast.BasicLit:
					if expr.Kind == token.STRING {
						s, err := strconv.Unquote(expr.Value)
						if err != nil {
							t.Fatalf("unquote %s: %v", expr.Value, err)
						}
						values = append(values, s)
					}
				case *ast.CallExpr:
					if len(expr.Args) == 1 {
						if lit, ok := expr.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
							s, err := strconv.Unquote(lit.Value)
							if err != nil {
								t.Fatalf("unquote %s: %v", lit.Value, err)
							}
							values = append(values, s)
						}
					}
				}
			}
		}
	}
	sort.Strings(values)
	return values
}

func parseYAMLValues(t *testing.T, path string, linePattern *regexp.Regexp, ignorePrefix string) []string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var values []string
	for _, line := range regexp.MustCompile(`\r?\n`).Split(string(body), -1) {
		if m := linePattern.FindStringSubmatch(line); len(m) == 2 {
			if ignorePrefix != "" && strings.HasPrefix(m[1], ignorePrefix) {
				continue
			}
			values = append(values, m[1])
		}
	}
	sort.Strings(values)
	return values
}

func assertSameStringSet(t *testing.T, kind string, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s mismatch between generated Go and telemetry/registry:\ngot:  %v\nwant: %v", kind, got, want)
	}
}
