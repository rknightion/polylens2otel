package telemetry

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploggrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
)

type ProviderOptions struct {
	Endpoint, Protocol, InstanceID, Token, ServiceName, ServiceVersion string
	Insecure                                                           bool
	Interval                                                           time.Duration
}
type Providers struct {
	Emitter Emitter
	metrics *sdkmetric.MeterProvider
	logs    *sdklog.LoggerProvider
	traces  *sdktrace.TracerProvider
}

var errOTLPInsecureRequired = errors.New("an http:// OTLP endpoint with Grafana Cloud credentials requires otlp.insecure=true; use https:// for TLS")

func NewProviders(ctx context.Context, o ProviderOptions) (*Providers, error) {
	if err := validateOTLPEnvHeaders(); err != nil {
		return nil, err
	}
	var h map[string]string
	if o.InstanceID != "" && o.Token != "" {
		h = map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(o.InstanceID+":"+o.Token))}
	}
	// Without Grafana credentials, the SDK reads headers from its environment.
	base := strings.TrimRight(o.Endpoint, "/")
	var mx sdkmetric.Exporter
	var lx sdklog.Exporter
	var tx sdktrace.SpanExporter
	var err error
	switch o.Protocol {
	case "", "http":
		if scheme, _, found := strings.Cut(base, ":"); found && strings.EqualFold(scheme, "http") && h != nil && !o.Insecure {
			return nil, errOTLPInsecureRequired
		}
		mo := []otlpmetrichttp.Option{otlpmetrichttp.WithEndpointURL(base + "/v1/metrics")}
		lo := []otlploghttp.Option{otlploghttp.WithEndpointURL(base + "/v1/logs")}
		to := []otlptracehttp.Option{otlptracehttp.WithEndpointURL(base + "/v1/traces")}
		if o.Insecure {
			mo = append(mo, otlpmetrichttp.WithInsecure())
			lo = append(lo, otlploghttp.WithInsecure())
			to = append(to, otlptracehttp.WithInsecure())
		}
		if h != nil {
			client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: refuseRedirect}
			mo = append(mo, otlpmetrichttp.WithHeaders(h), otlpmetrichttp.WithHTTPClient(client))
			lo = append(lo, otlploghttp.WithHeaders(h), otlploghttp.WithHTTPClient(client))
			to = append(to, otlptracehttp.WithHeaders(h), otlptracehttp.WithHTTPClient(client))
		} else {
			if client, err := otlpEnvHTTPClient("METRICS"); err != nil {
				return nil, err
			} else if client != nil {
				mo = append(mo, otlpmetrichttp.WithHTTPClient(client))
			}
			if client, err := otlpEnvHTTPClient("LOGS"); err != nil {
				return nil, err
			} else if client != nil {
				lo = append(lo, otlploghttp.WithHTTPClient(client))
			}
			if client, err := otlpEnvHTTPClient("TRACES"); err != nil {
				return nil, err
			} else if client != nil {
				to = append(to, otlptracehttp.WithHTTPClient(client))
			}
		}
		if mx, err = otlpmetrichttp.New(ctx, mo...); err != nil {
			return nil, err
		}
		if lx, err = otlploghttp.New(ctx, lo...); err != nil {
			return nil, err
		}
		if tx, err = otlptracehttp.New(ctx, to...); err != nil {
			return nil, err
		}
	case "grpc":
		grpcBase, grpcInsecure, gerr := normaliseGRPCEndpoint(base, o.Insecure)
		if gerr != nil {
			return nil, gerr
		}
		// With credentials configured, plaintext must be asked for by name
		// and not only implied by the URL scheme.
		if h != nil && grpcInsecure && !o.Insecure {
			return nil, errOTLPInsecureRequired
		}
		mo := []otlpmetricgrpc.Option{otlpmetricgrpc.WithEndpoint(grpcBase)}
		lo := []otlploggrpc.Option{otlploggrpc.WithEndpoint(grpcBase)}
		to := []otlptracegrpc.Option{otlptracegrpc.WithEndpoint(grpcBase)}
		if h != nil {
			mo = append(mo, otlpmetricgrpc.WithHeaders(h))
			lo = append(lo, otlploggrpc.WithHeaders(h))
			to = append(to, otlptracegrpc.WithHeaders(h))
		}
		if grpcInsecure {
			mo = append(mo, otlpmetricgrpc.WithInsecure())
			lo = append(lo, otlploggrpc.WithInsecure())
			to = append(to, otlptracegrpc.WithInsecure())
		}
		if mx, err = otlpmetricgrpc.New(ctx, mo...); err != nil {
			return nil, err
		}
		if lx, err = otlploggrpc.New(ctx, lo...); err != nil {
			return nil, err
		}
		if tx, err = otlptracegrpc.New(ctx, to...); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("unsupported OTLP protocol")
	}
	res, err := resource.New(ctx, resource.WithAttributes(semconv.ServiceNameKey.String(o.ServiceName), attribute.String("service.version", o.ServiceVersion)))
	if err != nil {
		return nil, err
	}
	if o.Interval <= 0 {
		o.Interval = 15 * time.Second
	}
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithResource(res), sdkmetric.WithReader(sdkmetric.NewPeriodicReader(mx, sdkmetric.WithInterval(o.Interval))))
	lp := sdklog.NewLoggerProvider(sdklog.WithResource(res), sdklog.WithProcessor(sdklog.NewBatchProcessor(lx)))
	tp := sdktrace.NewTracerProvider(sdktrace.WithResource(res), sdktrace.WithBatcher(tx))
	otel.SetMeterProvider(mp)
	otel.SetTracerProvider(tp)
	return &Providers{Emitter: NewEmitter(mp.Meter(o.ServiceName), lp.Logger(o.ServiceName), tp.Tracer(o.ServiceName)), metrics: mp, logs: lp, traces: tp}, nil
}

// The SDK reads environment settings before applying explicit exporter options.
// Check its token and escape syntax first, leaving decoding and precedence to it.
var otlpHeaderName = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

func validateOTLPEnvHeaders() error {
	for _, prefix := range []string{"", "METRICS_", "LOGS_", "TRACES_"} {
		key := "OTEL_EXPORTER_OTLP_" + prefix + "HEADERS"
		raw := os.Getenv(key)
		if raw == "" {
			continue
		}
		for pair := range strings.SplitSeq(raw, ",") {
			name, value, found := strings.Cut(pair, "=")
			if !found || !otlpHeaderName.MatchString(strings.TrimSpace(name)) {
				return fmt.Errorf("invalid %s: expected comma-separated name=value pairs with valid header names", key)
			}
			if _, err := url.PathUnescape(value); err != nil {
				return fmt.Errorf("invalid %s: check percent encoding in header values", key)
			}
		}
	}
	return nil
}

func refuseRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// The SDK only accepts a whole HTTP client, not a redirect policy. Supply a
// client when env headers can carry credentials and keep the SDK's TLS and
// timeout settings for that signal. Otherwise leave the SDK client alone.
func otlpEnvHTTPClient(signal string) (*http.Client, error) {
	const general = "OTEL_EXPORTER_OTLP_"
	specific := general + signal + "_"
	env := func(prefix, setting string) string { return strings.TrimSpace(os.Getenv(prefix + setting)) }
	if env(specific, "HEADERS") == "" && env(general, "HEADERS") == "" {
		return nil, nil
	}

	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: refuseRedirect}
	for _, prefix := range []string{specific, general} {
		if ms, err := strconv.Atoi(env(prefix, "TIMEOUT")); err == nil {
			client.Timeout = time.Duration(ms) * time.Millisecond
			break
		}
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	for _, prefix := range []string{specific, general} {
		if ca := env(prefix, "CERTIFICATE"); ca != "" {
			pem, err := os.ReadFile(ca)
			if err != nil {
				return nil, fmt.Errorf("read CA certificate from %sCERTIFICATE", prefix)
			}
			cfg.RootCAs = x509.NewCertPool()
			if !cfg.RootCAs.AppendCertsFromPEM(pem) {
				return nil, fmt.Errorf("no PEM CA certificates in %sCERTIFICATE", prefix)
			}
			break
		}
	}
	for _, prefix := range []string{specific, general} {
		cert, key := env(prefix, "CLIENT_CERTIFICATE"), env(prefix, "CLIENT_KEY")
		if cert != "" && key != "" {
			pair, err := tls.LoadX509KeyPair(cert, key)
			if err != nil {
				return nil, fmt.Errorf("load client certificate pair from %sCLIENT_CERTIFICATE and %sCLIENT_KEY", prefix, prefix)
			}
			cfg.Certificates = []tls.Certificate{pair}
			break
		}
	}
	if cfg.RootCAs != nil || len(cfg.Certificates) > 0 {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = cfg
		client.Transport = transport
	}
	return client, nil
}

// normaliseGRPCEndpoint prepares a gRPC endpoint. gRPC exporters take host:port
// or a native gRPC target such as dns:///name:4317 or unix:///path, and those
// pass through unchanged. Only http and https URLs are rewritten: the result is
// the URL host, and an http scheme means plaintext. NewProviders additionally
// requires insecure for that when credentials are configured.
func normaliseGRPCEndpoint(endpoint string, insecure bool) (string, bool, error) {
	scheme, _, found := strings.Cut(endpoint, "://")
	if !found || (scheme != "http" && scheme != "https") {
		return endpoint, insecure, nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return "", false, errors.New("invalid OTLP gRPC endpoint")
	}
	return u.Host, insecure || scheme == "http", nil
}

func (p *Providers) Shutdown(ctx context.Context) error {
	return errors.Join(p.metrics.Shutdown(ctx), p.logs.Shutdown(ctx), p.traces.Shutdown(ctx))
}
