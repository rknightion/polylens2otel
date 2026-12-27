package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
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

func validatePhoneTargets(targets map[string]string) error {
	deviceIDs := make([]string, 0, len(targets))
	for deviceID := range targets {
		deviceIDs = append(deviceIDs, deviceID)
	}
	slices.Sort(deviceIDs)
	for _, deviceID := range deviceIDs {
		if _, err := ParsePhoneAddress(targets[deviceID]); err != nil {
			return fmt.Errorf("phone.targets[%q]: %w", deviceID, err)
		}
	}
	return nil
}

// ParsePhoneAddress validates a phone target address (bare IP, hostname, host:port,
// or explicit HTTPS base URL) and returns its canonical HTTPS base URL.
func ParsePhoneAddress(raw string) (*url.URL, error) {
	if hasControlChar(raw) {
		return nil, errors.New("phone address must not contain control characters")
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("phone address must not be empty")
	}
	if strings.Contains(trimmed, "://") {
		return ParsePhoneBaseURL(trimmed)
	}
	if strings.ContainsAny(trimmed, "/?#@\\") {
		return nil, errors.New("phone address must be a host, IP, or HTTPS URL without path, query, fragment, or userinfo")
	}
	if addr, err := netip.ParseAddr(trimmed); err == nil && addr.Is6() {
		return ParsePhoneBaseURL("https://[" + trimmed + "]")
	}
	return ParsePhoneBaseURL("https://" + trimmed)
}

// ParsePhoneBaseURL validates an explicit HTTPS base URL for a phone target and
// returns a canonical URL with lowercase scheme, validated host/port, and empty path.
func ParsePhoneBaseURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, errors.New("phone base URL must not be empty")
	}
	for i := range len(raw) {
		if raw[i] <= 0x20 || raw[i] == 0x7f {
			return nil, errors.New("phone base URL must not contain whitespace or control characters")
		}
	}
	if strings.ContainsAny(raw, "?#@\\") {
		return nil, errors.New("phone base URL must not contain userinfo, query, fragment, or backslash")
	}
	if !strings.Contains(raw, "://") {
		return nil, errors.New("phone base URL must be an HTTPS URL")
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Opaque != "" || u.Host == "" {
		return nil, errors.New("phone base URL must be an HTTPS URL")
	}
	if u.User != nil {
		return nil, errors.New("phone base URL must not contain userinfo")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" || u.RawPath != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("phone base URL must not contain a path, query, or fragment")
	}
	host := u.Hostname()
	if host == "" {
		return nil, errors.New("phone base URL must specify a host")
	}
	port := u.Port()
	if port != "" {
		if err := validatePort(port); err != nil {
			return nil, err
		}
	}
	var wantHost string
	if addr, err := netip.ParseAddr(host); err == nil {
		if err := ValidatePhoneIP(addr); err != nil {
			return nil, err
		}
		switch {
		case port != "":
			wantHost = net.JoinHostPort(host, port)
		case addr.Is6():
			wantHost = "[" + host + "]"
		default:
			wantHost = host
		}
	} else {
		if !isValidPhoneHostname(host) {
			return nil, errors.New("phone base URL host is invalid")
		}
		if port != "" {
			wantHost = net.JoinHostPort(host, port)
		} else {
			wantHost = host
		}
	}
	if u.Host != wantHost {
		return nil, errors.New("phone base URL host or port is malformed")
	}
	return &url.URL{Scheme: "https", Host: wantHost}, nil
}

// ValidatePhoneIP rejects IP literals that cannot address a routable or local test phone.
func ValidatePhoneIP(addr netip.Addr) error {
	if !addr.IsValid() {
		return errors.New("phone IP address is invalid")
	}
	if addr.Zone() != "" {
		return errors.New("phone IP address must not include a zone identifier")
	}
	ip := addr.Unmap()
	if ip.IsUnspecified() || (ip.Is4() && ip.As4()[0] == 0) {
		return errors.New("phone IP address must not be unspecified")
	}
	if ip.IsMulticast() || ip.IsLinkLocalMulticast() {
		return errors.New("phone IP address must not be multicast")
	}
	if ip.IsLinkLocalUnicast() {
		return errors.New("phone IP address must not be link-local")
	}
	if ip == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return errors.New("phone IP address must not be broadcast")
	}
	return nil
}

func hasControlChar(s string) bool {
	for i := range len(s) {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func validatePort(port string) error {
	if port == "" || port[0] == '0' {
		return errors.New("phone port must be between 1 and 65535")
	}
	for i := range len(port) {
		if port[i] < '0' || port[i] > '9' {
			return errors.New("phone port must be numeric")
		}
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		return errors.New("phone port must be between 1 and 65535")
	}
	return nil
}

func isValidPhoneHostname(host string) bool {
	if host == "" || strings.ContainsAny(host, "[]%") {
		return false
	}
	trimmed := strings.TrimSuffix(host, ".")
	if trimmed == "" || len(trimmed) > 253 {
		return false
	}
	labels := strings.Split(trimmed, ".")
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if !isASCIIAlphaNum(label[0]) || !isASCIIAlphaNum(label[len(label)-1]) {
			return false
		}
		for i := range len(label) {
			c := label[i]
			if !isASCIIAlphaNum(c) && c != '-' {
				return false
			}
		}
	}
	// Reject an all-numeric final label so malformed IPv4 literals or integer IPs
	// cannot pass as hostnames (RFC 3696 section 2).
	last := labels[len(labels)-1]
	allDigits := true
	for i := range len(last) {
		if last[i] < '0' || last[i] > '9' {
			allDigits = false
			break
		}
	}
	return !allDigits
}

func isASCIIAlphaNum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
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
