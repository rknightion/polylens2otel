package phone

import (
	"slices"
	"sync/atomic"

	"github.com/rknightion/polylens2otel/internal/collector"
)

// ServiceTargets is the integration seam populated after target discovery.
const ServiceTargets = "phone.targets"

// TargetSet publishes an immutable target snapshot to all phone collectors.
// An in-flight collection keeps its snapshot until its next run.
type TargetSet struct {
	targets atomic.Pointer[[]Target]
}

// NewTargetSet starts with the given targets, which may be empty.
func NewTargetSet(targets []Target) *TargetSet {
	s := new(TargetSet)
	s.Replace(targets)
	return s
}

// Replace publishes a new target snapshot, including an empty one.
func (s *TargetSet) Replace(targets []Target) {
	snapshot := slices.Clone(targets)
	s.targets.Store(&snapshot)
}

func (s *TargetSet) snapshot() []Target {
	if targets := s.targets.Load(); targets != nil {
		return *targets
	}
	return nil
}

func Register(d collector.Deps) {
	if d.Config == nil || !d.Config.Phone.Enabled || d.Registry == nil {
		return
	}
	intervals := d.Config.Collectors
	switch targets := d.Service(ServiceTargets).(type) {
	case *TargetSet:
		d.Registry.Register(&statusCollector{targets: targets, interval: intervals.PhoneStatus})
		d.Registry.Register(linesCollector{targets: targets, interval: intervals.PhoneLines})
		d.Registry.Register(newConfig(targets, d.Config.Phone.ConfigParams, intervals.PhoneConfig))
		d.Registry.Register(newCallLogs(targets, d.Config.State.Dir, intervals.PhoneCallLogs))
		d.Registry.Register(newNetworkInfo(targets, intervals.PhoneNetworkInfo))
	case []Target:
		if len(targets) == 0 {
			return
		}
		d.Registry.Register(NewStatus(targets, intervals.PhoneStatus))
		d.Registry.Register(NewLines(targets, intervals.PhoneLines))
		d.Registry.Register(NewConfig(targets, d.Config.Phone.ConfigParams, intervals.PhoneConfig))
		d.Registry.Register(NewCallLogs(targets))
		d.Registry.Register(NewNetworkInfo(targets))
	}
}
