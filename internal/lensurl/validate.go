// Package lensurl validates Poly Lens endpoint URLs.
package lensurl

import (
	"fmt"
	"net/netip"
	"net/url"
	"strings"
)

// ValidateHTTPS checks that rawURL uses https with a non-empty host, or http
// with a loopback host. Returned errors name setting without echoing rawURL or
// any userinfo it may contain.
func ValidateHTTPS(setting, rawURL string) error {
	return validate(setting, rawURL, "https", "http")
}

// ValidateWSS checks that rawURL uses wss with a non-empty host, or ws with a
// loopback host. Returned errors name setting without echoing rawURL or any
// userinfo it may contain.
func ValidateWSS(setting, rawURL string) error {
	return validate(setting, rawURL, "wss", "ws")
}

func validate(setting, rawURL, encryptedScheme, loopbackScheme string) error {
	if strings.TrimSpace(rawURL) == "" || strings.TrimSpace(rawURL) != rawURL {
		return fmt.Errorf("%s must use %s (or %s for a loopback host) with a non-empty host", setting, encryptedScheme, loopbackScheme)
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		// Never include err because url.Error embeds rawURL and any userinfo.
		return fmt.Errorf("%s must be a valid %s URL (or %s for a loopback host) with a non-empty host", setting, encryptedScheme, loopbackScheme)
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("%s must use %s (or %s for a loopback host) with a non-empty host", setting, encryptedScheme, loopbackScheme)
	}
	switch strings.ToLower(u.Scheme) {
	case encryptedScheme:
		return nil
	case loopbackScheme:
		if !isLoopbackHost(host) {
			return fmt.Errorf("%s must use %s for non-loopback hosts", setting, encryptedScheme)
		}
		return nil
	default:
		return fmt.Errorf("%s must use %s (or %s for a loopback host)", setting, encryptedScheme, loopbackScheme)
	}
}

func isLoopbackHost(host string) bool {
	trimmed := strings.TrimSuffix(strings.ToLower(host), ".")
	if trimmed == "localhost" || strings.HasSuffix(trimmed, ".localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	return addr.IsLoopback() || addr.Unmap().IsLoopback()
}
