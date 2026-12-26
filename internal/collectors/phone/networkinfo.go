package phone

import (
	"context"
	"time"

	"github.com/rknightion/polylens2otel/internal/collector"
	"github.com/rknightion/polylens2otel/internal/phoneclient"
	"github.com/rknightion/polylens2otel/internal/telemetry"
	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
)

const NetworkInfoID = "phone.network_info"

type networkInfoCollector struct {
	targets  *TargetSet
	interval time.Duration
}

func NewNetworkInfo(targets []Target) collector.Collector {
	if len(targets) == 0 {
		return newNetworkInfo(NewTargetSet(nil), 0)
	}
	return newNetworkInfo(NewTargetSet(targets), targets[0].NetworkInfoInterval)
}

func newNetworkInfo(targets *TargetSet, interval time.Duration) networkInfoCollector {
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	return networkInfoCollector{targets: targets, interval: interval}
}

func (networkInfoCollector) ID() string                { return NetworkInfoID }
func (c networkInfoCollector) Interval() time.Duration { return c.interval }

func (c networkInfoCollector) Collect(ctx context.Context, emitter telemetry.Emitter) error {
	targets := c.targets.snapshot()
	return collectTargets(ctx, len(targets), func(i int) error {
		target := targets[i]
		if probe(ctx, emitter, NetworkInfoID, target) != phoneclient.StateOK {
			return nil
		}
		info, err := target.API.NetworkInfo(ctx)
		if err != nil {
			return readFailure{"network info", err}
		}

		// Network-info payloads include the phone's address. It is deliberately
		// omitted from metric labels to avoid exposing a host identifier.
		target.Device.IP = ""
		return emitGauge(ctx, targetEmitter(emitter, target), semconv.PolyphoneNetworkInfoName, 1,
			telemetry.Attr{Key: string(semconv.DHCPEnabledKey), Value: info.DHCP},
			telemetry.Attr{Key: string(semconv.DHCPServerKey), Value: info.DHCPServer},
			telemetry.Attr{Key: string(semconv.DefaultGatewayKey), Value: info.DefaultGateway},
			telemetry.Attr{Key: string(semconv.SubnetMaskKey), Value: info.SubnetMask},
			telemetry.Attr{Key: string(semconv.BootServerOptionKey), Value: info.DHCPBootServerOption},
		)
	})
}
