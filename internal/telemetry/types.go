package telemetry

import (
	"context"
	"errors"
	"time"

	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
)

var ErrMissingTimestamp = errors.New("telemetry record has no event timestamp")

type Attr struct{ Key, Value string }
type Device struct{ ID, Name, MAC, Model, Site string }

// Attrs returns the populated device identity attributes.
func (d Device) Attrs() []Attr {
	attrs := make([]Attr, 0, 5)
	for _, attr := range [...]Attr{
		{Key: string(semconv.DeviceIDKey), Value: d.ID},
		{Key: string(semconv.DeviceNameKey), Value: d.Name},
		{Key: string(semconv.DeviceMACKey), Value: d.MAC},
		{Key: string(semconv.DeviceModelKey), Value: d.Model},
		{Key: string(semconv.SiteNameKey), Value: d.Site},
	} {
		if attr.Value != "" {
			attrs = append(attrs, attr)
		}
	}
	return attrs
}

type Emitter interface {
	Gauge(context.Context, string, float64, ...Attr) error
	Counter(context.Context, string, float64, ...Attr) error
	Histogram(context.Context, string, float64, ...Attr) error
	LogEvent(context.Context, string, string, time.Time, ...Attr) error
	StartSpan(context.Context, string, ...Attr) (context.Context, func(error))
	WithTenant(string) Emitter
	WithDevice(Device) Emitter
}
