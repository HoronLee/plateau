package server

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	auditconf "github.com/HoronLee/plateau/app/audit/service/internal/conf/gen"
	"github.com/HoronLee/plateau/app/audit/service/internal/service"
	auditnats "github.com/HoronLee/plateau/security/audit/nats"
	natspb "github.com/Servora-Kit/servora/api/go/servora/infra/nats/v1"
	svrnats "github.com/Servora-Kit/servora/transport/server/nats"
	cloudevents "github.com/cloudevents/sdk-go/v2"
	"github.com/nats-io/nats.go/jetstream"
	"google.golang.org/protobuf/proto"
)

const (
	defaultStreamMaxAge     = 7 * 24 * time.Hour
	defaultStreamDuplicates = 2 * time.Minute
)

// NewNATSServer verifies mandatory NATS JetStream connectivity and constructs
// the inbound CloudEvents pull consumer server backed by transport/server/nats.
func NewNATSServer(
	natsCfg *natspb.NATS,
	auditCfg *auditconf.Audit,
	events *service.EventService,
	l *slog.Logger,
) (*svrnats.Server, error) {
	log := l.With("scope", "audit/server/nats")

	cfg := &auditconf.Audit{}
	if auditCfg != nil {
		cfg = proto.Clone(auditCfg).(*auditconf.Audit)
	}
	if err := cfg.Apply(); err != nil {
		return nil, fmt.Errorf("audit nats config: %w", err)
	}

	handleBatch := func(ctx context.Context, msgs []jetstream.Msg) error {
		decoded := make([]cloudevents.Event, 0, len(msgs))
		for _, msg := range msgs {
			ev, decodeErr := auditnats.DecodeMsg(msg.Headers(), msg.Data())
			if decodeErr != nil {
				log.WarnContext(ctx, "dropping undecodable nats audit message",
					"subject", msg.Subject(),
					"err", decodeErr,
				)
				continue
			}
			decoded = append(decoded, *ev)
		}
		if len(decoded) == 0 {
			return nil
		}
		return events.IngestEvents(ctx, decoded)
	}

	sub := svrnats.Subscription{
		Stream:        cfg.GetStream(),
		Consumer:      cfg.GetConsumer(),
		FilterSubject: cfg.GetSubject(),
		Handler:       handleBatch,
	}
	if cfg.GetAutoCreateStream() {
		sub.StreamConfig = &jetstream.StreamConfig{
			Name:       cfg.GetStream(),
			Subjects:   []string{cfg.GetSubject()},
			Storage:    jetstream.FileStorage,
			Retention:  jetstream.LimitsPolicy,
			MaxAge:     defaultStreamMaxAge,
			Duplicates: defaultStreamDuplicates,
		}
	}

	return svrnats.NewServer(
		natsCfg,
		svrnats.WithLogger(log),
		svrnats.WithBatchSize(int(cfg.GetBatchSize())),
		svrnats.WithFlushInterval(cfg.GetFlushInterval().AsDuration()),
		svrnats.WithSubscription(sub),
	)
}
