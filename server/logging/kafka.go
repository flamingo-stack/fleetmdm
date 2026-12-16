package logging

// >>> OPENFRAME(kafka-result-log): native Kafka log writer — openframe/docs/kafka-result-log.md

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	hostctx "github.com/fleetdm/fleet/v4/server/contexts/host"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/twmb/franz-go/pkg/kgo"
)

type kafkaProducer interface {
	ProduceSync(ctx context.Context, rs ...*kgo.Record) kgo.ProduceResults
	Close()
}

type kafkaLogWriter struct {
	client  kafkaProducer
	topic   string
	timeout time.Duration
}

type kafkaEnvelope struct {
	TeamID *uint           `json:"team_id"`
	HostID *uint           `json:"host_id"`
	Log    json.RawMessage `json:"log"`
}

const kafkaPluginName = "kafka"

func isKafkaPluginEnabled(config Config) bool {
	return config.Plugin == kafkaPluginName && config.Kafka.Enabled
}

func newKafkaJSONLogger(name string, config KafkaConfig) (fleet.JSONLogger, error) {
	writer, err := NewKafkaLogWriter(config)
	if err != nil {
		return nil, fmt.Errorf("create kafka %s logger: %w", name, err)
	}
	return writer, nil
}

// A shorter timeout fails every write before a broker can answer.
const minKafkaTimeout = time.Second

func NewKafkaLogWriter(config KafkaConfig) (*kafkaLogWriter, error) {
	seeds := splitBrokers(config.Brokers)
	if len(seeds) == 0 {
		return nil, errors.New("kafka brokers missing")
	}
	if config.Topic == "" {
		return nil, errors.New("kafka topic missing")
	}
	if config.Timeout < minKafkaTimeout {
		return nil, fmt.Errorf("kafka timeout %s is below the minimum %s", config.Timeout, minKafkaTimeout)
	}

	options := kafkaClientOptions(seeds, config)
	client, err := kgo.NewClient(options...)
	if err != nil {
		return nil, ctxerr.Wrap(context.Background(), err, "create kafka client")
	}

	return newKafkaLogWriter(client, config.Topic, config.Timeout), nil
}

func kafkaClientOptions(seeds []string, config KafkaConfig) []kgo.Opt {
	attemptTimeout := config.Timeout / 2
	options := []kgo.Opt{
		kgo.SeedBrokers(seeds...),
		kgo.DefaultProduceTopic(config.Topic),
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

func newKafkaLogWriter(client kafkaProducer, topic string, timeout time.Duration) *kafkaLogWriter {
	return &kafkaLogWriter{client: client, topic: topic, timeout: timeout}
}

func (w *kafkaLogWriter) Write(ctx context.Context, logs []json.RawMessage) error {
	if len(logs) == 0 {
		return nil
	}

	teamID, hostID := w.origin(ctx)
	key := recordKey(hostID)
	records := make([]*kgo.Record, 0, len(logs))
	for _, log := range logs {
		value, err := json.Marshal(kafkaEnvelope{TeamID: teamID, HostID: hostID, Log: log})
		if err != nil {
			return ctxerr.Wrap(ctx, err, "kafka marshal envelope")
		}
		records = append(records, &kgo.Record{Topic: w.topic, Key: key, Value: value})
	}

	produceCtx, cancel := context.WithTimeout(ctx, w.timeout)
	defer cancel()
	if err := w.client.ProduceSync(produceCtx, records...).FirstErr(); err != nil {
		return ctxerr.Wrap(ctx, err, "kafka produce")
	}
	return nil
}

func (w *kafkaLogWriter) Close() {
	w.client.Close()
}

func (w *kafkaLogWriter) origin(ctx context.Context) (teamID, hostID *uint) {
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
