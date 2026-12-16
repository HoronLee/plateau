package nats

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	auditpb "github.com/HoronLee/plateau/api/gen/go/plateau/security/audit/v1"
	"github.com/HoronLee/plateau/security"
	"github.com/HoronLee/plateau/security/audit"
	natspb "github.com/Servora-Kit/servora/api/go/servora/infra/nats/v1"
	infranats "github.com/Servora-Kit/servora/infra/nats"
	cloudevents "github.com/cloudevents/sdk-go/v2"
	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func startTestJetStream(t *testing.T) string {
	t.Helper()
	ns, err := natsserver.NewServer(&natsserver.Options{
		Host:      "127.0.0.1",
		Port:      -1,
		JetStream: true,
		StoreDir:  t.TempDir(),
		NoLog:     true,
		NoSigs:    true,
	})
	if err != nil {
		t.Fatalf("natsserver.NewServer: %v", err)
	}
	go ns.Start()
	if !ns.ReadyForConnections(5 * time.Second) {
		ns.Shutdown()
		t.Fatal("embedded nats-server not ready")
	}
	t.Cleanup(ns.Shutdown)
	return ns.ClientURL()
}

func TestEncodeDecodeBinaryAndStructuredRoundTrip(t *testing.T) {
	original := sampleEvent(t)

	for _, tc := range []struct {
		name string
		mode Mode
	}{
		{name: "binary", mode: BinaryMode},
		{name: "structured-json", mode: StructuredJSONMode},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg, err := EncodeMsg(DefaultSubject, original, tc.mode)
			if err != nil {
				t.Fatalf("EncodeMsg() error = %v", err)
			}
			if msg.Subject != DefaultSubject {
				t.Fatalf("subject = %q, want %q", msg.Subject, DefaultSubject)
			}

			decoded, err := DecodeMsg(msg.Header, msg.Data)
			if err != nil {
				t.Fatalf("DecodeMsg() error = %v", err)
			}
			if decoded.ID() != original.ID() ||
				decoded.Source() != original.Source() ||
				decoded.Type() != original.Type() ||
				decoded.Subject() != original.Subject() ||
				!decoded.Time().Equal(original.Time()) {
				t.Fatalf("decoded envelope mismatch: got %+v, want %+v", decoded, original)
			}
			if got := decoded.Extensions()[audit.ExtActorID]; got != "user-1" {
				t.Fatalf("actorid = %v, want user-1", got)
			}
			if string(decoded.Data()) != `{"name":"users/user-1"}` {
				t.Fatalf("data = %s, want {\"name\":\"users/user-1\"}", string(decoded.Data()))
			}
		})
	}

	t.Run("case-insensitive raw headers", func(t *testing.T) {
		rawHeaders := nats.Header{
			"ce-specversion": []string{"1.0"},
			"CE-ID":          []string{"ev-case-1"},
			"Ce-Source":      []string{"//identity.service"},
			"ce-type":        []string{audit.DefaultRPCEventType},
			"Content-Type":   []string{cloudevents.ApplicationJSON},
		}
		decoded, err := DecodeMsg(rawHeaders, []byte(`{"ok":true}`))
		if err != nil {
			t.Fatalf("DecodeMsg(mixed case) error = %v", err)
		}
		if decoded.ID() != "ev-case-1" || decoded.Source() != "//identity.service" {
			t.Fatalf("unexpected decoded event: %+v", decoded)
		}
	})

	t.Run("validation errors", func(t *testing.T) {
		if _, err := EncodeMsg("", original, BinaryMode); err == nil {
			t.Fatal("EncodeMsg(empty subject) = nil, want error")
		}
		if _, err := EncodeMsg(DefaultSubject, original, Mode(99)); err == nil {
			t.Fatal("EncodeMsg(invalid mode) = nil, want error")
		}
		if _, err := DecodeMsg(nil, []byte("plain")); err == nil {
			t.Fatal("DecodeMsg(non-cloudevent) = nil, want error")
		}
	})
}

func TestRealJetStreamEmitWithDedup(t *testing.T) {
	url := startTestJetStream(t)
	js, cleanup, err := infranats.New(&natspb.NATS{Urls: []string{url}}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("infranats.New: %v", err)
	}
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	const customSubject = "tenant.orders.audit"
	stream, err := js.CreateStream(ctx, jetstream.StreamConfig{
		Name:       "TENANT_AUDIT",
		Subjects:   []string{customSubject},
		Duplicates: time.Minute,
	})
	if err != nil {
		t.Fatalf("CreateStream: %v", err)
	}

	auditor, err := NewDefault(
		&auditpb.AuditEmitter{
			Enabled: true,
			Subject: new(customSubject),
		},
		js,
		nil,
	)
	if err != nil {
		t.Fatalf("NewDefault() error = %v", err)
	}

	reqCtx, cancelReq := context.WithCancel(ctx)
	ev := audit.NewEvent(
		reqCtx,
		audit.WithSource("//identity.service"),
		audit.WithSubject("/plateau.identity.v1.UserService/DisableUser"),
		audit.WithCategory(audit.CategoryResource),
		audit.WithActor(security.Actor{Type: security.ActorTypeHuman, ID: "admin-1"}),
		audit.WithResource("identity.plateau.dev/User", "users/u-9"),
	)
	if err := auditor.Emit(reqCtx, ev); err != nil {
		t.Fatalf("Emit() error = %v", err)
	}
	// Duplicate emit with same event ID should be deduplicated by Nats-Msg-Id.
	if err := auditor.Emit(reqCtx, ev); err != nil {
		t.Fatalf("duplicate Emit() error = %v", err)
	}
	cancelReq()

	select {
	case <-js.PublishAsyncComplete():
	case <-ctx.Done():
		t.Fatal("timed out waiting for PublishAsyncComplete")
	}

	info, err := stream.Info(ctx)
	if err != nil {
		t.Fatalf("stream.Info: %v", err)
	}
	if info.State.Msgs != 1 {
		t.Fatalf("stream msgs = %d, want 1 (deduplicated via Nats-Msg-Id)", info.State.Msgs)
	}

	rawMsg, err := stream.GetMsg(ctx, 1)
	if err != nil {
		t.Fatalf("stream.GetMsg(1): %v", err)
	}
	decoded, err := DecodeMsg(rawMsg.Header, rawMsg.Data)
	if err != nil {
		t.Fatalf("DecodeMsg: %v", err)
	}
	if decoded.ID() != ev.ID() || decoded.Subject() != ev.Subject() {
		t.Fatalf("decoded = (%q, %q), want (%q, %q)", decoded.ID(), decoded.Subject(), ev.ID(), ev.Subject())
	}
	if got := decoded.Extensions()[audit.ExtResourceName]; got != "users/u-9" {
		t.Fatalf("resourcename = %v, want users/u-9", got)
	}
}

func TestEmitNonBlockingOnUnboundSubjectAndClosedConnLogsError(t *testing.T) {
	url := startTestJetStream(t)
	logs := &lockedBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, nil))

	js, cleanup, err := infranats.New(&natspb.NATS{Urls: []string{url}}, logger)
	if err != nil {
		t.Fatalf("infranats.New: %v", err)
	}

	auditor, err := NewDefault(&auditpb.AuditEmitter{
		Enabled: true,
		Subject: new("missing.audit.subject"),
	}, js, logger)
	if err != nil {
		cleanup()
		t.Fatalf("NewDefault(): %v", err)
	}

	ev := sampleEvent(t)
	start := time.Now()
	if err := auditor.Emit(context.Background(), ev); err != nil {
		cleanup()
		t.Fatalf("Emit() error = %v, want nil (async enqueue)", err)
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		cleanup()
		t.Fatalf("Emit() blocked for %s on unbound subject", elapsed)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		out := logs.String()
		if strings.Contains(out, "async jetstream publish failed") && strings.Contains(out, ev.ID()) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(logs.String(), ev.ID()) {
		cleanup()
		t.Fatalf("expected async publish error log with event id, got:\n%s", logs.String())
	}

	// Closing the connection triggers synchronous PublishMsgAsync error, which is logged without failing Emit.
	cleanup()
	if err := auditor.Emit(context.Background(), ev); err != nil {
		t.Fatalf("Emit(closed conn) error = %v, want nil", err)
	}
	if !strings.Contains(logs.String(), "audit nats publish failed") {
		t.Fatalf("expected sync publish error log on closed conn, got:\n%s", logs.String())
	}
}

func TestNewDefault(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	disabledAuditor, err := NewDefault(&auditpb.AuditEmitter{Enabled: false}, nil, logger)
	if err != nil || disabledAuditor == nil {
		t.Fatalf("NewDefault(disabled, nil js) = (%v, %v), want non-nil Noop auditor", disabledAuditor, err)
	}
	if noopAuditor, err := NewDefault(nil, nil, logger); err != nil || noopAuditor == nil {
		t.Fatalf("NewDefault(nil, nil js) = (%v, %v), want non-nil Noop auditor", noopAuditor, err)
	}

	if _, err := NewDefault(&auditpb.AuditEmitter{
		Enabled: true,
	}, nil, logger); err == nil {
		t.Fatal("NewDefault(enabled, nil js) succeeded, want error")
	}

	url := startTestJetStream(t)
	js, cleanup, err := infranats.New(&natspb.NATS{Urls: []string{url}}, logger)
	if err != nil {
		t.Fatalf("infranats.New: %v", err)
	}
	defer cleanup()

	natsAuditor, err := NewDefault(&auditpb.AuditEmitter{
		Enabled: true,
		Subject: new(DefaultSubject),
	}, js, logger)
	if err != nil || natsAuditor == nil {
		t.Fatalf("NewDefault(enabled, valid js) = (%v, %v), want non-nil auditor", natsAuditor, err)
	}
}

func sampleEvent(t *testing.T) cloudevents.Event {
	t.Helper()
	ev := cloudevents.NewEvent()
	ev.SetID("0196ed7a-0000-7000-8000-000000000001")
	ev.SetSource("//identity.service")
	ev.SetType(audit.DefaultRPCEventType)
	ev.SetSubject("/plateau.identity.v1.UserService/CreateUser")
	ev.SetTime(time.Date(2026, 11, 24, 8, 0, 0, 123456789, time.UTC))
	ev.SetExtension(audit.ExtCategory, audit.CategoryResource)
	ev.SetExtension(audit.ExtActorType, string(security.ActorTypeHuman))
	ev.SetExtension(audit.ExtActorID, "user-1")
	if err := ev.SetData(cloudevents.ApplicationJSON, []byte(`{"name":"users/user-1"}`)); err != nil {
		t.Fatalf("SetData: %v", err)
	}
	return ev
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
