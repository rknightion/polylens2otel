package main

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	phonecollector "github.com/rknightion/polylens2otel/internal/collectors/phone"
	"github.com/rknightion/polylens2otel/internal/config"
	"github.com/rknightion/polylens2otel/internal/lensclient"
	"github.com/rknightion/polylens2otel/internal/lensstream"
	"github.com/rknightion/polylens2otel/internal/telemetry"
)

func refreshDevices(ctx context.Context, cfg *config.Config, lens *lensclient.Client, emitter telemetry.Emitter, logger *slog.Logger,
	devices []lensclient.Device, targets *phonecollector.TargetSet, resolve func(context.Context, []lensclient.Device) ([]phonecollector.Target, error),
) error {
	streamMetadata := newStreamDeviceMetadata(devices)
	var stopStream context.CancelFunc
	var streamDone <-chan error
	stop := func() error {
		if stopStream == nil {
			return nil
		}
		stopStream()
		err := <-streamDone // Let the old session disconnect before starting its replacement.
		stopStream, streamDone = nil, nil
		return err
	}
	defer func() { _ = stop() }()
	restartStream := func(devices []lensclient.Device) error {
		if err := stop(); err != nil {
			return err
		}
		if !cfg.Lens.Stream.Enabled || len(devices) == 0 || ctx.Err() != nil {
			return nil
		}
		ids := make([]string, 0, len(devices))
		for _, device := range devices {
			ids = append(ids, device.ID)
		}
		slices.Sort(ids)
		stream, err := lensstream.New(lensstream.Config{
			URL: cfg.Lens.WebSocketURL, TokenSource: lens.AccessToken, DeviceIDs: slices.Compact(ids),
			DeviceMetadata: streamMetadata.Lookup,
			AckTimeout:     cfg.Lens.Stream.AckTimeout, MinBackoff: cfg.Lens.Stream.MinBackoff,
			MaxBackoff: cfg.Lens.Stream.MaxBackoff, Emitter: emitter,
		})
		if err != nil {
			return err
		}
		streamCtx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		stopStream, streamDone = cancel, done
		go func() {
			defer close(done)
			defer cancel()
			done <- stream.Run(streamCtx)
		}()
		return nil
	}

	applied := discoveryInventory(devices)
	if err := restartStream(devices); err != nil {
		return err
	}
	ticker := time.NewTicker(cfg.Collectors.LensDevices)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-streamDone:
			return err
		case <-ticker.C:
			_, devices, err := discoverDevices(ctx, lens, cfg.Lens.Tenants, cfg.Cardinality.MaxDevices)
			if err != nil {
				if ctx.Err() == nil {
					logger.Warn("could not refresh Lens devices", "error", err)
				}
				continue
			}
			found := discoveryInventory(devices)
			if maps.Equal(applied, found) {
				continue
			}
			streamMetadata.Replace(devices)
			resolved, err := resolve(ctx, devices)
			if err != nil {
				if ctx.Err() == nil {
					logger.Warn("could not refresh phone targets", "error", err)
				}
				continue
			}
			if ctx.Err() != nil {
				return nil
			}
			targets.Replace(resolved)
			if !maps.EqualFunc(applied, found, func(_, _ discoveredDevice) bool { return true }) {
				if err := restartStream(devices); err != nil {
					return err
				}
			}
			applied = found
		}
	}
}

// Stream routing depends on the device IDs and reported addresses. Other
// metadata updates phone and stream telemetry in place without restarting the
// WebSocket session.
type deviceRoute struct{ tenant, id, address string }

type discoveredDevice struct {
	device telemetry.Device
	siteID string
}

func discoveryInventory(devices []lensclient.Device) map[deviceRoute]discoveredDevice {
	inventory := make(map[deviceRoute]discoveredDevice, len(devices))
	for _, d := range devices {
		address := strings.TrimSpace(d.InternalIP)
		siteID := ""
		if d.Site != nil {
			siteID = d.Site.ID
		}
		inventory[deviceRoute{d.TenantID, d.ID, address}] = discoveredDevice{
			device: phoneDevice(d, address),
			siteID: siteID,
		}
	}
	return inventory
}

type streamDeviceKey struct{ tenantID, deviceID string }
type streamSiteKey struct{ tenantID, siteID string }

type streamMetadataSnapshot struct {
	devices map[streamDeviceKey]lensstream.DeviceMetadata
	sites   map[streamSiteKey]string
}

type streamDeviceMetadata struct {
	snapshot atomic.Pointer[streamMetadataSnapshot]
}

func newStreamDeviceMetadata(devices []lensclient.Device) *streamDeviceMetadata {
	m := new(streamDeviceMetadata)
	m.Replace(devices)
	return m
}

func (m *streamDeviceMetadata) Replace(devices []lensclient.Device) {
	snap := &streamMetadataSnapshot{
		devices: make(map[streamDeviceKey]lensstream.DeviceMetadata, len(devices)),
		sites:   make(map[streamSiteKey]string),
	}
	for _, d := range devices {
		meta := lensstream.DeviceMetadata{Model: d.HardwareModel}
		if d.Site != nil {
			meta.SiteID = d.Site.ID
			meta.SiteName = d.Site.Name
			if d.Site.ID != "" && d.Site.Name != "" {
				snap.sites[streamSiteKey{d.TenantID, d.Site.ID}] = d.Site.Name
			}
		}
		snap.devices[streamDeviceKey{d.TenantID, d.ID}] = meta
	}
	m.snapshot.Store(snap)
}

func (m *streamDeviceMetadata) Lookup(tenantID, deviceID, siteID string) (lensstream.DeviceMetadata, bool) {
	snap := m.snapshot.Load()
	if snap == nil {
		return lensstream.DeviceMetadata{}, false
	}
	meta, ok := snap.devices[streamDeviceKey{tenantID, deviceID}]
	if !ok {
		return lensstream.DeviceMetadata{}, false
	}
	switch {
	case siteID == "":
		meta.SiteID = ""
		meta.SiteName = ""
	case meta.SiteID != "" && siteID != meta.SiteID:
		meta.SiteID = siteID
		meta.SiteName = snap.sites[streamSiteKey{tenantID, siteID}]
	}
	return meta, true
}
