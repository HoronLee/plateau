package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	auditv1 "github.com/HoronLee/plateau/api/gen/go/plateau/audit/v1"
	"github.com/HoronLee/plateau/app/audit/service/internal/biz"
	auditconf "github.com/HoronLee/plateau/app/audit/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/audit/service/internal/service"
	"github.com/HoronLee/plateau/security/audit"
	auditnats "github.com/HoronLee/plateau/security/audit/nats"
	natspb "github.com/Servora-Kit/servora/api/go/servora/infra/nats/v1"
	corecrud "github.com/Servora-Kit/servora/crud"
	cloudevents "github.com/cloudevents/sdk-go/v2"
	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"google.golang.org/protobuf/types/known/durationpb"
)

type captureRepo struct {
	mu        sync.Mutex
	events    []*auditv1.Event
	failFirst atomic.Bool
	attempts  atomic.Int32
}

func (c *captureRepo) SaveBatch(_ context.Context, batch []*auditv1.Event) error {
	c.attempts.Add(1)
	if c.failFirst.CompareAndSwap(true, false) {
		return errors.New("simulated transient clickhouse write error")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, batch...)
	return nil
}

func (c *captureRepo) GetByID(context.Context, string) (*auditv1.Event, error) {
	return nil, biz.ErrEventNotFound
}

func (c *captureRepo) List(_ context.Context, query corecrud.ListQuery) (corecrud.ListResult[*auditv1.Event], error) {
	return corecrud.NewListResult(query, []*auditv1.Event{}, "", nil)
}

func (c *captureRepo) ListServices(context.Context) ([]string, error) {
	return nil, nil
}

func (c *captureRepo) snapshot() []*auditv1.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	cp := make([]*auditv1.Event, len(c.events))
	copy(cp, c.events)
	return cp
}

func startEmbeddedNATS(t *testing.T) string {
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

func TestNewNATSServerFailFast(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	uc, _ := biz.NewEventUsecase(&captureRepo{}, logger)
	svc, _ := service.NewEventService(uc)

	if _, err := NewNATSServer(nil, &auditconf.Audit{}, svc, logger); err == nil {
		t.Fatal("NewNATSServer(nil natsCfg) succeeded, want error")
	}
	if _, err := NewNATSServer(&natspb.NATS{}, &auditconf.Audit{}, svc, logger); err == nil {
		t.Fatal("NewNATSServer(empty urls) succeeded, want error")
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	deadAddr := ln.Addr().String()
	_ = ln.Close()

	if _, err := NewNATSServer(&natspb.NATS{
		Urls:    []string{"nats://" + deadAddr},
		Timeout: durationpb.New(300 * time.Millisecond),
	}, &auditconf.Audit{}, svc, logger); err == nil {
		t.Fatal("NewNATSServer(unreachable broker) succeeded, want error")
	}

	// Missing stream with auto_create_stream=false must fail fast.
	natsURL := startEmbeddedNATS(t)
	autoCreate := false
	if _, err := NewNATSServer(&natspb.NATS{
		Urls:    []string{natsURL},
		Timeout: durationpb.New(time.Second),
	}, &auditconf.Audit{
		AutoCreateStream: &autoCreate,
	}, svc, logger); err == nil {
		t.Fatal("NewNATSServer(auto_create_stream=false, missing stream) succeeded, want error")
	}
}

func TestNATSServerDualModeDecodePoisonSkipAndRetry(t *testing.T) {
	natsURL := startEmbeddedNATS(t)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	repo := &captureRepo{}
	repo.failFirst.Store(true)

	uc, err := biz.NewEventUsecase(repo, logger)
	if err != nil {
		t.Fatalf("NewEventUsecase: %v", err)
	}
	svc, err := service.NewEventService(uc)
	if err != nil {
		t.Fatalf("NewEventService: %v", err)
	}

	streamName := "PLATEAU_AUDIT_TEST"
	subject := "plateau.audit.test"
	consumer := "audit-test-consumer"
	batchSize := int32(10)
	autoCreate := true

	ns, err := NewNATSServer(
		&natspb.NATS{
			Urls:    []string{natsURL},
			Name:    "audit-test",
			Timeout: durationpb.New(2 * time.Second),
		},
		&auditconf.Audit{
			Stream:           &streamName,
			Subject:          &subject,
			Consumer:         &consumer,
			AutoCreateStream: &autoCreate,
			BatchSize:        &batchSize,
			FlushInterval:    durationpb.New(100 * time.Millisecond),
		},
		svc,
		logger,
	)
	if err != nil {
		t.Fatalf("NewNATSServer: %v", err)
	}

	nc, err := nats.Connect(natsURL)
	if err != nil {
		t.Fatalf("nats.Connect(producer): %v", err)
	}
	t.Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatalf("jetstream.New: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	makeCE := func(id string) cloudevents.Event {
		ev := cloudevents.NewEvent()
		ev.SetID(id)
		ev.SetType(audit.DefaultRPCEventType)
		ev.SetSource("identity.service")
		ev.SetSubject("/plateau.identity.v1.AuthnService/Login")
		ev.SetTime(now)
		ev.SetExtension(audit.ExtCategory, audit.CategoryAuthn)
		ev.SetExtension(audit.ExtActorType, "human")
		ev.SetExtension(audit.ExtActorID, "u-"+id)
		ev.SetExtension(audit.ExtOutcome, audit.OutcomeSuccess)
		_ = ev.SetData(cloudevents.ApplicationJSON, []byte(`{"ok":true}`))
		return ev
	}

	binMsg, err := auditnats.EncodeMsg(subject, makeCE("bin-1"), auditnats.BinaryMode)
	if err != nil {
		t.Fatalf("EncodeMsg(binary): %v", err)
	}
	structMsg, err := auditnats.EncodeMsg(subject, makeCE("struct-1"), auditnats.StructuredJSONMode)
	if err != nil {
		t.Fatalf("EncodeMsg(structured): %v", err)
	}
	poisonHeaders := nats.Header{}
	poisonHeaders.Set(auditnats.ContentTypeHeader, auditnats.CloudEventsJSONContentType)
	poisonMsg := &nats.Msg{
		Subject: subject,
		Header:  poisonHeaders,
		Data:    []byte("{corrupted-json"),
	}

	pubCtx, cancelPub := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelPub()
	for _, m := range []*nats.Msg{poisonMsg, binMsg, structMsg} {
		if _, err := js.PublishMsg(pubCtx, m); err != nil {
			t.Fatalf("PublishMsg: %v", err)
		}
	}

	srvCtx, cancelSrv := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- ns.Start(srvCtx) }()

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if len(repo.snapshot()) >= 2 {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}

	stopCtx, cancelStop := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelStop()
	if err := ns.Stop(stopCtx); err != nil {
		t.Fatalf("ns.Stop: %v", err)
	}
	cancelSrv()
	if startErr := <-errCh; startErr != nil && !errors.Is(startErr, context.Canceled) {
		t.Fatalf("ns.Start: %v", startErr)
	}

	got := repo.snapshot()
	if len(got) != 2 {
		t.Fatalf("persisted events = %d, want 2 (attempts=%d, events=%+v)", len(got), repo.attempts.Load(), got)
	}
	if repo.attempts.Load() < 2 {
		t.Fatalf("SaveBatch attempts = %d, want >= 2 after transient write failure retry", repo.attempts.Load())
	}
}
