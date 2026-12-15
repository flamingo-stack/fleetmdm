package logging

// >>> OPENFRAME(kafka-result-log): per-query Kafka result log sink — openframe/docs/kafka-result-log.md

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	hostctx "github.com/fleetdm/fleet/v4/server/contexts/host"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/twmb/franz-go/pkg/kgo"
)

type KafkaConfig struct {
	Brokers          string
	Timeout          time.Duration
	IdempotentWrites bool
}

type kafkaProducer interface {
	ProduceSync(ctx context.Context, rs ...*kgo.Record) kgo.ProduceResults
	Close()
}

type KafkaResultLogWriter struct {
	client  kafkaProducer
	timeout time.Duration
}

var _ fleet.OpenframeResultLogWriter = (*KafkaResultLogWriter)(nil)

type kafkaEnvelope struct {
	TeamID *uint           `json:"team_id"`
	HostID *uint           `json:"host_id"`
	Log    json.RawMessage `json:"log"`
}

func NewKafkaResultLogWriter(config KafkaConfig) (*KafkaResultLogWriter, error) {
	seeds := splitBrokers(config.Brokers)
	if len(seeds) == 0 {
		return nil, errors.New("kafka brokers missing")
	}

	options := kafkaClientOptions(seeds, config)
	client, err := kgo.NewClient(options...)
	if err != nil {
		return nil, ctxerr.Wrap(context.Background(), err, "create kafka client")
	}

	return newKafkaResultLogWriter(client, config.Timeout), nil
}

func kafkaClientOptions(seeds []string, config KafkaConfig) []kgo.Opt {
	attemptTimeout := config.Timeout / 2
	options := []kgo.Opt{
		kgo.SeedBrokers(seeds...),
		kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.RecordDeliveryTimeout(config.Timeout),
		kgo.ProduceRequestTimeout(attemptTimeout),
		kgo.RequestTimeoutOverhead(attemptTimeout),
	}
	if !config.IdempotentWrites {
		options = append(options, kgo.DisableIdempotentWrite())
	}
	return options
}

func newKafkaResultLogWriter(client kafkaProducer, timeout time.Duration) *KafkaResultLogWriter {
	return &KafkaResultLogWriter{client: client, timeout: timeout}
}

func (w *KafkaResultLogWriter) Write(ctx context.Context, logs []fleet.OpenframeResultLog) error {
	if len(logs) == 0 {
		return nil
	}

	records, err := w.buildRecords(ctx, logs)
	if err != nil {
		return err
	}

	produceCtx, cancel := context.WithTimeout(ctx, w.timeout)
	defer cancel()
	if err := w.client.ProduceSync(produceCtx, records...).FirstErr(); err != nil {
		return ctxerr.Wrap(ctx, err, "kafka produce")
	}
	return nil
}

func (w *KafkaResultLogWriter) Close() {
	w.client.Close()
}

func (w *KafkaResultLogWriter) buildRecords(ctx context.Context, logs []fleet.OpenframeResultLog) ([]*kgo.Record, error) {
	teamID, hostID := w.origin(ctx)
	key := recordKey(hostID)
	records := make([]*kgo.Record, 0, len(logs))
	for _, log := range logs {
		value, err := json.Marshal(kafkaEnvelope{TeamID: teamID, HostID: hostID, Log: log.Log})
		if err != nil {
			return nil, ctxerr.Wrap(ctx, err, "kafka marshal envelope")
		}
		records = append(records, &kgo.Record{Topic: log.Topic, Key: key, Value: value})
	}
	return records, nil
}

func (w *KafkaResultLogWriter) origin(ctx context.Context) (teamID, hostID *uint) {
	host, hasHost := hostctx.FromContext(ctx)
	if hasHost {
		hostID = &host.ID
		teamID = host.TeamID
	}
	if pinned, isPinned := fleet.OpenframeTeamID(ctx); isPinned {
		teamID = &pinned
	}
	return teamID, hostID
}

func recordKey(hostID *uint) []byte {
	if hostID == nil {
		return nil
	}
	return []byte(strconv.FormatUint(uint64(*hostID), 10))
}

func splitBrokers(brokers string) []string {
	var seeds []string
	for _, broker := range strings.Split(brokers, ",") {
		broker = strings.TrimSpace(broker)
		if broker != "" {
			seeds = append(seeds, broker)
		}
	}
	return seeds
}

// <<< OPENFRAME(kafka-result-log)
