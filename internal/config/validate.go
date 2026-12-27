package config

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/rknightion/polylens2otel/internal/lensurl"
)

const maxPhoneConfigParams = 50

func validatePhoneConfigParams(params []string) error {
	if len(params) > maxPhoneConfigParams {
		return fmt.Errorf("phone.config_params must contain at most %d parameters", maxPhoneConfigParams)
	}
	return nil
}

type collectorInterval struct {
	key    string
	period time.Duration
}

func (c CollectorConfig) validateLensIntervals() error {
	return validateCollectorIntervals([]collectorInterval{
		{"collectors.lens_devices", c.LensDevices},
		{"collectors.lens_active_calls", c.LensActiveCalls},
		{"collectors.lens_firmware", c.LensFirmware},
		{"collectors.lens_cdr", c.LensCDR},
	})
}

func (c CollectorConfig) validatePhoneIntervals() error {
	return validateCollectorIntervals([]collectorInterval{
		{"collectors.phone_status", c.PhoneStatus},
		{"collectors.phone_lines", c.PhoneLines},
		{"collectors.phone_config", c.PhoneConfig},
	})
}

func validateCollectorIntervals(intervals []collectorInterval) error {
	for _, interval := range intervals {
		if interval.period <= 0 {
			return fmt.Errorf("%s must be positive", interval.key)
		}
	}
	return nil
}

func validatePyroscopeEndpoint(endpoint string) error {
	if strings.TrimSpace(endpoint) == "" {
		return nil
	}
	const setting = "profiling.pyroscope.endpoint"
	if err := lensurl.ValidateHTTPS(setting, endpoint); err != nil {
		return err
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		// Never include err because url.Error embeds rawURL and any userinfo.
		return fmt.Errorf("%s must be a valid https URL (or http for a loopback host) with a non-empty host", setting)
	}
	if u.User != nil {
		return fmt.Errorf("%s must not include userinfo", setting)
	}
	if u.RawQuery != "" || u.ForceQuery {
		return fmt.Errorf("%s must not include a query string", setting)
	}
	if u.Fragment != "" || u.RawFragment != "" || strings.Contains(endpoint, "#") {
		return fmt.Errorf("%s must not include a fragment", setting)
	}
	return nil
}
