package phone

import (
	"time"

	"github.com/rknightion/polylens2otel/internal/collector"
	"github.com/rknightion/polylens2otel/internal/config"
)

// ServiceTargets is the integration seam populated after target discovery.
const ServiceTargets = "phone.targets"

func Register(d collector.Deps) {
	if d.Config == nil || !d.Config.Phone.Enabled || d.Registry == nil {
		return
	}
	targets, ok := d.Service(ServiceTargets).([]Target)
	if !ok || len(targets) == 0 {
		return
	}
	intervals := d.Config.Collectors
	defaults := config.Default().Collectors
	d.Registry.Register(NewStatus(targets, phoneInterval(intervals.PhoneStatus, defaults.PhoneStatus)))
	d.Registry.Register(NewLines(targets, phoneInterval(intervals.PhoneLines, defaults.PhoneLines)))
	d.Registry.Register(NewConfig(targets, d.Config.Phone.ConfigParams, phoneInterval(intervals.PhoneConfig, defaults.PhoneConfig)))
	d.Registry.Register(NewCallLogs(targets))
	d.Registry.Register(NewNetworkInfo(targets))
}

// Non-positive periods use the default so the scheduler can start its ticker.
func phoneInterval(interval, fallback time.Duration) time.Duration {
	if interval <= 0 {
		return fallback
	}
	return interval
}
