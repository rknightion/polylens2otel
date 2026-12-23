package phone

import "github.com/rknightion/polylens2otel/internal/collector"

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
	d.Registry.Register(NewStatus(targets, intervals.PhoneStatus))
	d.Registry.Register(NewLines(targets, intervals.PhoneLines))
	d.Registry.Register(NewConfig(targets, d.Config.Phone.ConfigParams, intervals.PhoneConfig))
	d.Registry.Register(NewCallLogs(targets))
	d.Registry.Register(NewNetworkInfo(targets))
}
