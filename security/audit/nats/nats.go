// Package nats provides the NATS JetStream audit backend for security/audit and
// the CloudEvents v1.0 NATS protocol binding (binary and structured JSON modes)
// shared by producers and consumers.
package nats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	auditpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/audit/v1"
	"github.com/HoronLee/plateau/security/audit"
	cloudevents "github.com/cloudevents/sdk-go/v2"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"google.golang.org/protobuf/proto"
)

const (
	// DefaultSubject is the platform control-plane audit NATS subject.
	DefaultSubject = "plateau.audit.events"

	ContentTypeHeader               = "content-type"
	CloudEventsJSONContentType      = "application/cloudevents+json"
	DefaultBinaryDataContentType    = "application/octet-stream"
	CloudEventsHeaderPrefix         = "ce-"
	CloudEventsSpecVersionHeaderKey = "ce-specversion"
)

// Mode selects the CloudEvents v1.0 NATS protocol binding format.
type Mode int

const (
	BinaryMode Mode = iota
	StructuredJSONMode
)

// Config configures a NATS JetStream audit backend over a borrowed
// jetstream.JetStream whose connection lifecycle is managed by infra/nats.
type Config struct {
	Subject string
	Mode    Mode
	Logger  *slog.Logger
}

// NewDefault constructs an audit.Auditor from AuditEmitter configuration over
// a borrowed jetstream.JetStream. When cfg is nil or disabled it returns
// audit.Noop(); when enabled and js is nil, startup fails immediately.
func NewDefault(cfg *auditpb.AuditEmitter, js jetstream.JetStream, l *slog.Logger) (audit.Auditor, error) {
	if cfg == nil || !cfg.GetEnabled() {
		return audit.Noop(), nil
	}
	cloned := proto.Clone(cfg).(*auditpb.AuditEmitter)
	if err := cloned.Apply(); err != nil {
		return nil, err
	}
	return New(js, Config{
		Subject: cloned.GetSubject(),
		Mode:    BinaryMode,
		Logger:  l,
	})
}

// New constructs a NATS JetStream-backed audit.Auditor publishing asynchronously
// to cfg.Subject (defaulting to DefaultSubject) via non-blocking PublishMsgAsync
// with Nats-Msg-Id deduplication so broker stalls never block business responses.
// The caller retains ownership of js and flushes/drains it on shutdown.
func New(js jetstream.JetStream, cfg Config) (audit.Auditor, error) {
	if js == nil {
		return nil, errors.New("audit/nats: jetstream client is nil")
	}
	if cfg.Mode != BinaryMode && cfg.Mode != StructuredJSONMode {
		return nil, fmt.Errorf("audit/nats: unsupported mode %d", cfg.Mode)
	}
	subject := strings.TrimSpace(cfg.Subject)
	if subject == "" {
		subject = DefaultSubject
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return auditor{
		js:      js,
		subject: subject,
		mode:    cfg.Mode,
		logger:  logger,
	}, nil
}

type auditor struct {
	js      jetstream.JetStream
	subject string
	mode    Mode
	logger  *slog.Logger
}

func (a auditor) Emit(ctx context.Context, event cloudevents.Event) error {
	msg, err := EncodeMsg(a.subject, event, a.mode)
	if err != nil {
		return err
	}

	var opts []jetstream.PublishOpt
	if id := strings.TrimSpace(event.ID()); id != "" {
		opts = append(opts, jetstream.WithMsgID(id))
	}
	if _, pubErr := a.js.PublishMsgAsync(msg, opts...); pubErr != nil {
		a.logger.ErrorContext(context.WithoutCancel(ctx), "audit nats publish failed",
			slog.String("subject", a.subject),
			slog.String("event_id", event.ID()),
			slog.String("operation", event.Subject()),
			slog.String("error", pubErr.Error()),
		)
	}
	return nil
}

// EncodeMsg encodes a CloudEvents v1.0 event into a NATS message using the
// CloudEvents v1.0 NATS protocol binding (ce- header prefix for binary mode or
// application/cloudevents+json for structured JSON mode).
func EncodeMsg(subject string, event cloudevents.Event, mode Mode) (*nats.Msg, error) {
	subject = strings.TrimSpace(subject)
	if subject == "" {
		return nil, errors.New("audit/nats: subject is empty")
	}

	switch mode {
	case BinaryMode:
		headers := make(nats.Header, 8+len(event.Extensions()))
		specVersion := event.SpecVersion()
		if specVersion == "" {
			specVersion = cloudevents.VersionV1
		}
		headers.Set(CloudEventsSpecVersionHeaderKey, specVersion)
		headers.Set("ce-id", event.ID())
		headers.Set("ce-source", event.Source())
		headers.Set("ce-type", event.Type())
		if v := event.Subject(); v != "" {
			headers.Set("ce-subject", v)
		}
		if v := event.DataSchema(); v != "" {
			headers.Set("ce-dataschema", v)
		}
		if t := event.Time(); !t.IsZero() {
			headers.Set("ce-time", t.UTC().Format(time.RFC3339Nano))
		}

		exts := event.Extensions()
		extKeys := make([]string, 0, len(exts))
		for k := range exts {
			extKeys = append(extKeys, k)
		}
		slices.Sort(extKeys)
		for _, k := range extKeys {
			headers.Set(CloudEventsHeaderPrefix+k, fmt.Sprint(exts[k]))
		}

		data := slices.Clone(event.Data())
		ct := event.DataContentType()
		if ct == "" && len(data) > 0 {
			ct = DefaultBinaryDataContentType
		}
		if ct != "" {
			headers.Set(ContentTypeHeader, ct)
		}
		return &nats.Msg{
			Subject: subject,
			Header:  headers,
			Data:    data,
		}, nil

	case StructuredJSONMode:
		raw, err := json.Marshal(event)
		if err != nil {
			return nil, fmt.Errorf("audit/nats: marshal structured event: %w", err)
		}
		headers := nats.Header{}
		headers.Set(ContentTypeHeader, CloudEventsJSONContentType)
		return &nats.Msg{
			Subject: subject,
			Header:  headers,
			Data:    raw,
		}, nil

	default:
		return nil, fmt.Errorf("audit/nats: unsupported mode %d", mode)
	}
}

// DecodeMsg decodes a NATS message produced in either CloudEvents v1.0 binary
// content mode (ce- headers, matched case-insensitively) or structured JSON mode.
func DecodeMsg(headers nats.Header, data []byte) (*cloudevents.Event, error) {
	ct := mediaType(headerValue(headers, ContentTypeHeader))
	if strings.EqualFold(ct, CloudEventsJSONContentType) {
		var ev cloudevents.Event
		if err := json.Unmarshal(data, &ev); err != nil {
			return nil, fmt.Errorf("audit/nats: unmarshal structured event: %w", err)
		}
		if ev.SpecVersion() == "" || ev.ID() == "" || ev.Source() == "" || ev.Type() == "" {
			return nil, errors.New("audit/nats: structured event missing required attributes")
		}
		return &ev, nil
	}

	specVersion := headerValue(headers, CloudEventsSpecVersionHeaderKey)
	if specVersion == "" {
		return nil, errors.New("audit/nats: message has neither structured content-type nor ce-specversion header")
	}

	ev := cloudevents.NewEvent(specVersion)
	for k, vals := range headers {
		if len(vals) == 0 {
			continue
		}
		lower := strings.ToLower(k)
		if !strings.HasPrefix(lower, CloudEventsHeaderPrefix) {
			continue
		}
		attr := strings.TrimPrefix(lower, CloudEventsHeaderPrefix)
		val := vals[0]
		switch attr {
		case "specversion":
			ev.SetSpecVersion(val)
		case "id":
			ev.SetID(val)
		case "source":
			ev.SetSource(val)
		case "type":
			ev.SetType(val)
		case "subject":
			ev.SetSubject(val)
		case "dataschema":
			ev.SetDataSchema(val)
		case "time":
			ts, err := time.Parse(time.RFC3339Nano, val)
			if err != nil {
				ts, err = time.Parse(time.RFC3339, val)
				if err != nil {
					return nil, fmt.Errorf("audit/nats: invalid ce-time %q: %w", val, err)
				}
			}
			ev.SetTime(ts.UTC())
		default:
			if attr != "" {
				ev.SetExtension(attr, val)
			}
		}
	}

	if ev.ID() == "" || ev.Source() == "" || ev.Type() == "" {
		return nil, errors.New("audit/nats: binary event missing required attributes")
	}
	if len(data) > 0 || ct != "" {
		dataCT := headerValue(headers, ContentTypeHeader)
		if dataCT == "" {
			dataCT = DefaultBinaryDataContentType
		}
		if err := ev.SetData(dataCT, slices.Clone(data)); err != nil {
			return nil, fmt.Errorf("audit/nats: set binary event data: %w", err)
		}
	}
	return &ev, nil
}

func headerValue(headers nats.Header, key string) string {
	for k, vals := range headers {
		if len(vals) > 0 && strings.EqualFold(k, key) {
			return vals[0]
		}
	}
	return ""
}

func mediaType(ct string) string {
	base, _, _ := strings.Cut(ct, ";")
	return strings.TrimSpace(base)
}
