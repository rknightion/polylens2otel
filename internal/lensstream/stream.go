// Package lensstream implements the edge-triggered Lens device subscription.
package lensstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/rknightion/polylens2otel/internal/backoff"
	"github.com/rknightion/polylens2otel/internal/lensurl"
	"github.com/rknightion/polylens2otel/internal/telemetry"
	"github.com/rknightion/polylens2otel/internal/telemetry/semconv"
)

const (
	subprotocol      = "graphql-transport-ws"
	connectionInit   = "connection_init"
	connectionAck    = "connection_ack"
	subscribeMessage = "subscribe"
	nextMessage      = "next"
	completeMessage  = "complete"
	operationID      = "1"
)

const subscription = `subscription DevStream($deviceIDs: [ID!]!) {
  deviceStream(deviceIds: $deviceIDs) {
    connected externalIp hardwareRevision id macAddress modelId name productId roomId siteId softwareBuild softwareVersion tenantId
  }
}`

// DeviceMetadata supplies polled inventory attributes that deviceStream frames
// omit (site.name) or report differently from deviceSearch (device.model).
type DeviceMetadata struct {
	Model    string
	SiteID   string
	SiteName string
}

// Config contains the subscription's runtime settings. Token or TokenSource
// must return environment-backed application credentials; neither is included
// in errors.
type Config struct {
	URL            string
	Token          string
	TokenSource    func(context.Context) (string, error)
	DeviceIDs      []string
	DeviceMetadata func(tenantID, deviceID, siteID string) (DeviceMetadata, bool)
	AckTimeout     time.Duration
	MinBackoff     time.Duration
	MaxBackoff     time.Duration
	Emitter        telemetry.Emitter
}

// Stream owns one graphql-transport-ws connection for all configured devices.
type Stream struct {
	cfg Config
}

// New validates the stream URL and constructs a Stream.
func New(cfg Config) (*Stream, error) {
	if err := lensurl.ValidateWSS("lens stream URL", cfg.URL); err != nil {
		return nil, err
	}
	return &Stream{cfg: cfg}, nil
}

// Run reconnects until ctx is cancelled. It deliberately imposes no deadline
// after acknowledgement: deviceStream is edge-triggered and is quiet when no
// device attribute changes.
func (s *Stream) Run(ctx context.Context) error {
	if err := s.validate(); err != nil {
		return err
	}
	for failures := 0; ; failures++ {
		if failures > 0 {
			if err := s.cfg.Emitter.Counter(ctx, semconv.StreamReconnectsName, 1); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return fmt.Errorf("emit stream reconnect: %w", err)
			}
			delay := backoff.Exponential(s.cfg.MinBackoff, s.cfg.MaxBackoff, failures)
			if err := backoff.Sleep(ctx, delay); err != nil {
				return contextResult(err)
			}
		}
		err := s.session(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if err == nil {
			return nil
		}
	}
}

func (s *Stream) validate() error {
	if err := lensurl.ValidateWSS("lens stream URL", s.cfg.URL); err != nil {
		return err
	}
	if strings.TrimSpace(s.cfg.Token) == "" && s.cfg.TokenSource == nil {
		return errors.New("lens stream token is required")
	}
	if len(s.cfg.DeviceIDs) == 0 {
		return errors.New("lens stream requires at least one device ID")
	}
	if s.cfg.Emitter == nil {
		return errors.New("lens stream emitter is required")
	}
	if s.cfg.AckTimeout <= 0 {
		return errors.New("lens stream acknowledgement timeout must be positive")
	}
	if s.cfg.MinBackoff <= 0 || s.cfg.MaxBackoff < s.cfg.MinBackoff {
		return errors.New("invalid Lens stream reconnect backoff")
	}
	return nil
}

func (s *Stream) session(ctx context.Context) (err error) {
	token := s.cfg.Token
	if s.cfg.TokenSource != nil {
		var err error
		token, err = s.cfg.TokenSource(ctx)
		if err != nil {
			return fmt.Errorf("get Lens stream token: %w", err)
		}
	}
	if strings.TrimSpace(token) == "" {
		return errors.New("lens stream token source returned an empty token")
	}
	conn, response, dialErr := websocket.Dial(ctx, s.cfg.URL, &websocket.DialOptions{
		HTTPHeader:   http.Header{"authorization": []string{"Bearer " + token}},
		Subprotocols: []string{subprotocol},
		// The handshake carries the Lens token: connect to the configured URL only.
		HTTPClient: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	})
	var responseCloseErr error
	if response != nil && response.Body != nil {
		// Dial closes the handshake body itself; the explicit close documents
		// ownership for static analysis and is safe on the already-closed body.
		responseCloseErr = response.Body.Close()
	}
	if dialErr != nil {
		return errors.Join(fmt.Errorf("dial Lens stream: %w", dialErr), responseCloseErr)
	}
	if responseCloseErr != nil {
		return errors.Join(fmt.Errorf("close Lens stream handshake response: %w", responseCloseErr), conn.CloseNow())
	}
	defer func() { err = errors.Join(err, conn.CloseNow()) }()

	if err := s.write(ctx, conn, frame{Type: connectionInit, Payload: map[string]any{"authorization": "Bearer " + token}}); err != nil {
		return fmt.Errorf("send Lens stream connection_init: %w", err)
	}
	ackCtx, cancel := context.WithTimeout(ctx, s.cfg.AckTimeout)
	ack, err := s.read(ackCtx, conn)
	cancel()
	if err != nil {
		return fmt.Errorf("wait for Lens stream acknowledgement: %w", err)
	}
	if ack.Type != connectionAck {
		return fmt.Errorf("unexpected Lens stream acknowledgement frame type %q", ack.Type)
	}
	if err := s.write(ctx, conn, frame{ID: operationID, Type: subscribeMessage, Payload: map[string]any{
		"query": subscription, "variables": map[string]any{"deviceIDs": s.cfg.DeviceIDs},
	}}); err != nil {
		return fmt.Errorf("start Lens stream subscription: %w", err)
	}
	if err := s.cfg.Emitter.Gauge(ctx, semconv.PolylensStreamConnectedName, 1); err != nil {
		return fmt.Errorf("emit connected Lens stream: %w", err)
	}
	defer s.cfg.Emitter.Gauge(context.Background(), semconv.PolylensStreamConnectedName, 0) //nolint:errcheck // context cancellation must not suppress the disconnect measurement.

	for {
		message, err := s.read(ctx, conn)
		if err != nil {
			return fmt.Errorf("read Lens stream: %w", err)
		}
		switch message.Type {
		case nextMessage:
			if err := s.emitDevice(ctx, message.Payload); err != nil {
				return err
			}
		case completeMessage:
			return errors.New("lens stream completed")
		case "error":
			return errors.New("lens stream returned a subscription error")
		}
	}
}

func (s *Stream) emitDevice(ctx context.Context, payload map[string]any) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode Lens stream payload: %w", err)
	}
	var result struct {
		Data struct {
			Device device `json:"deviceStream"`
		} `json:"data"`
	}
	if err := json.Unmarshal(encoded, &result); err != nil {
		return fmt.Errorf("decode Lens stream payload: %w", err)
	}
	d := result.Data.Device
	if d.ID == "" || d.TenantID == "" {
		return errors.New("lens stream device payload missing id or tenantId")
	}
	model := d.ProductID
	site := ""
	if s.cfg.DeviceMetadata != nil {
		if meta, ok := s.cfg.DeviceMetadata(d.TenantID, d.ID, d.SiteID); ok {
			model = meta.Model
			if d.SiteID != "" && (meta.SiteID == "" || meta.SiteID == d.SiteID) {
				site = meta.SiteName
			}
		}
	}
	emitter := s.cfg.Emitter.WithTenant(d.TenantID).WithDevice(telemetry.Device{
		ID: d.ID, Name: d.Name, MAC: d.MACAddress, Model: model, Site: site, IP: d.ExternalIP,
	})
	connected := 0.0
	if d.Connected {
		connected = 1
	}
	if err := emitter.Gauge(ctx, semconv.PolylensDeviceConnectedName, connected); err != nil {
		return fmt.Errorf("emit Lens streamed device connection: %w", err)
	}
	if err := emitter.Counter(ctx, semconv.StreamMessagesName, 1); err != nil {
		return fmt.Errorf("emit Lens stream message: %w", err)
	}
	if err := emitter.Gauge(ctx, semconv.StreamLastMessageSecondsName, 0); err != nil {
		return fmt.Errorf("emit Lens stream last message: %w", err)
	}
	return nil
}

func (s *Stream) read(ctx context.Context, conn *websocket.Conn) (frame, error) {
	_, raw, err := conn.Read(ctx)
	if err != nil {
		return frame{}, err
	}
	var message frame
	if err := json.Unmarshal(raw, &message); err != nil {
		return frame{}, fmt.Errorf("decode JSON frame: %w", err)
	}
	return message, nil
}

func (s *Stream) write(ctx context.Context, conn *websocket.Conn, message frame) error {
	raw, err := json.Marshal(message)
	if err != nil {
		return err
	}
	return conn.Write(ctx, websocket.MessageText, raw)
}

func contextResult(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	return err
}

type frame struct {
	ID      string         `json:"id,omitempty"`
	Type    string         `json:"type"`
	Payload map[string]any `json:"payload,omitempty"`
}

type device struct {
	Connected        bool   `json:"connected"`
	ExternalIP       string `json:"externalIp"`
	HardwareRevision string `json:"hardwareRevision"`
	ID               string `json:"id"`
	MACAddress       string `json:"macAddress"`
	ModelID          string `json:"modelId"`
	Name             string `json:"name"`
	ProductID        string `json:"productId"`
	RoomID           string `json:"roomId"`
	SiteID           string `json:"siteId"`
	SoftwareBuild    string `json:"softwareBuild"`
	SoftwareVersion  string `json:"softwareVersion"`
	TenantID         string `json:"tenantId"`
}
