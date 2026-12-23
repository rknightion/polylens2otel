package config

import (
	"fmt"
	"time"
)

const maxPhoneConfigParams = 50

func validatePhoneConfigParams(params []string) error {
	if len(params) > maxPhoneConfigParams {
		return fmt.Errorf("phone.config_params must contain at most %d parameters", maxPhoneConfigParams)
	}
	return nil
}

func (c CollectorConfig) validateLensIntervals() error {
	for _, interval := range []struct {
		key    string
		period time.Duration
	}{
		{"collectors.lens_devices", c.LensDevices},
		{"collectors.lens_active_calls", c.LensActiveCalls},
		{"collectors.lens_firmware", c.LensFirmware},
		{"collectors.lens_cdr", c.LensCDR},
	} {
		if interval.period <= 0 {
			return fmt.Errorf("%s must be positive", interval.key)
		}
	}
	return nil
}
