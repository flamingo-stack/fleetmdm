package logging

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	hostctx "github.com/fleetdm/fleet/v4/server/contexts/host"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

const kafkaTestTopic = "fleet.osquery.results"

func TestKafkaLogWriterPublishesEnvelopeKeyedByHost(t *testing.T) {
	cluster := newKafkaTestCluster(t)
	writer, err := NewKafkaLogWriter(kafkaTestConfig(cluster, 5*time.Second))
	require.NoError(t, err)
	t.Cleanup(writer.Close)

	teamID := uint(7)
	ctx := hostctx.NewContext(t.Context(), &fleet.Host{ID: 42, TeamID: &teamID})
	logs := []json.RawMessage{
		json.RawMessage(`{"name":"pack/team-7/processes","diffResults":{"added":[{"path":"/tmp/a"}]}}`),
		json.RawMessage(`{"name":"pack/team-7/processes","diffResults":{"removed":[{"path":"/tmp/b"}]}}`),
	}

	require.NoError(t, writer.Write(ctx, logs))

	records := consumeKafkaTestRecords(t, cluster, len(logs))
	for i, record := range records {
		assert.Equal(t, "42", string(record.Key))
		var envelope kafkaEnvelope
		require.NoError(t, json.Unmarshal(record.Value, &envelope))
		require.NotNil(t, envelope.TeamID)
		require.NotNil(t, envelope.HostID)
		assert.Equal(t, uint(7), *envelope.TeamID)
		assert.Equal(t, uint(42), *envelope.HostID)
		assert.JSONEq(t, string(logs[i]), string(envelope.Log))
	}
}

func TestKafkaLogWriterPinnedTeamWinsOverHostTeam(t *testing.T) {
	cluster := newKafkaTestCluster(t)
	writer, err := NewKafkaLogWriter(kafkaTestConfig(cluster, 5*time.Second))
	require.NoError(t, err)
	t.Cleanup(writer.Close)

	hostTeamID := uint(3)
	ctx := hostctx.NewContext(t.Context(), &fleet.Host{ID: 9, TeamID: &hostTeamID})
	ctx = fleet.NewOpenframeTeamContext(ctx, 11)

	require.NoError(t, writer.Write(ctx, []json.RawMessage{json.RawMessage(`{"name":"q"}`)}))

	records := consumeKafkaTestRecords(t, cluster, 1)
	var envelope kafkaEnvelope
	require.NoError(t, json.Unmarshal(records[0].Value, &envelope))
	require.NotNil(t, envelope.TeamID)
	assert.Equal(t, uint(11), *envelope.TeamID)
}

func TestKafkaLogWriterWithoutHostSendsNoKey(t *testing.T) {
	cluster := newKafkaTestCluster(t)
	writer, err := NewKafkaLogWriter(kafkaTestConfig(cluster, 5*time.Second))
	require.NoError(t, err)
	t.Cleanup(writer.Close)

	require.NoError(t, writer.Write(t.Context(), []json.RawMessage{json.RawMessage(`{"name":"q"}`)}))

	records := consumeKafkaTestRecords(t, cluster, 1)
	assert.Nil(t, records[0].Key)
	var envelope kafkaEnvelope
	require.NoError(t, json.Unmarshal(records[0].Value, &envelope))
	assert.Nil(t, envelope.HostID)
}

func TestKafkaLogWriterReturnsErrorWhenKafkaIsDown(t *testing.T) {
	cluster := newKafkaTestCluster(t)
	writer, err := NewKafkaLogWriter(kafkaTestConfig(cluster, time.Second))
	require.NoError(t, err)
	t.Cleanup(writer.Close)
	cluster.Close()

	err = writer.Write(t.Context(), []json.RawMessage{json.RawMessage(`{"name":"q"}`)})

	require.Error(t, err)
}

func TestKafkaLogWriterFailsInFlightRecordWithinTimeout(t *testing.T) {
	cluster := newKafkaTestCluster(t)
	writer, err := NewKafkaLogWriter(kafkaTestConfig(cluster, 2*time.Second))
	require.NoError(t, err)
	t.Cleanup(writer.Close)
	// Registered after writer.Close, so the held requests are released before the client closes.
	holdKafkaProduceRequests(t, cluster)

	started := time.Now()
	err = writer.Write(t.Context(), []json.RawMessage{json.RawMessage(`{"name":"q"}`)})
	elapsed := time.Since(started)

	require.Error(t, err)
	assert.Less(t, elapsed, 4*time.Second)
}

func TestKafkaClientDisablesIdempotentWritesByDefault(t *testing.T) {
	client := newKafkaTestClient(t, KafkaConfig{Brokers: "localhost:1", Topic: kafkaTestTopic, Timeout: 10 * time.Second})

	assert.Equal(t, true, client.OptValue(kgo.DisableIdempotentWrite))
	assert.Equal(t, 10*time.Second, client.OptValue(kgo.RecordDeliveryTimeout))
	assert.Equal(t, 5*time.Second, client.OptValue(kgo.ProduceRequestTimeout))
	assert.Equal(t, 5*time.Second, client.OptValue(kgo.RequestTimeoutOverhead))
}

func TestKafkaClientKeepsIdempotentWritesWhenConfigured(t *testing.T) {
	client := newKafkaTestClient(t, KafkaConfig{Brokers: "localhost:1", Topic: kafkaTestTopic, Timeout: 10 * time.Second, IdempotentWrites: true})

	assert.Equal(t, false, client.OptValue(kgo.DisableIdempotentWrite))
	assert.Equal(t, 10*time.Second, client.OptValue(kgo.RecordDeliveryTimeout))
}

func TestNewJSONLoggerRejectsKafkaPluginWhenFlagIsOff(t *testing.T) {
	cluster := newKafkaTestCluster(t)
	config := Config{Plugin: "kafka", Kafka: kafkaTestConfig(cluster, time.Second)}
	config.Kafka.Enabled = false

	logger, err := NewJSONLogger(t.Context(), "result", config, slog.New(slog.DiscardHandler))

	require.EqualError(t, err, "unknown result log plugin: kafka")
	assert.Nil(t, logger)
}

func TestNewJSONLoggerCreatesKafkaWriterWhenFlagIsOn(t *testing.T) {
	cluster := newKafkaTestCluster(t)
	config := Config{Plugin: "kafka", Kafka: kafkaTestConfig(cluster, time.Second)}

	logger, err := NewJSONLogger(t.Context(), "result", config, slog.New(slog.DiscardHandler))

	require.NoError(t, err)
	writer, isKafka := logger.(*kafkaLogWriter)
	require.True(t, isKafka)
	t.Cleanup(writer.Close)
}

func TestKafkaLogWriterSkipsEmptyBatch(t *testing.T) {
	writer, err := NewKafkaLogWriter(KafkaConfig{Brokers: "localhost:1", Topic: kafkaTestTopic, Timeout: time.Second})
	require.NoError(t, err)
	t.Cleanup(writer.Close)

	require.NoError(t, writer.Write(t.Context(), nil))
}

func TestNewKafkaLogWriterRequiresBrokersAndTopic(t *testing.T) {
	_, err := NewKafkaLogWriter(KafkaConfig{Brokers: " , ", Topic: kafkaTestTopic, Timeout: time.Second})
	require.ErrorContains(t, err, "kafka brokers missing")

	_, err = NewKafkaLogWriter(KafkaConfig{Brokers: "localhost:9092", Timeout: time.Second})
	require.ErrorContains(t, err, "kafka topic missing")
}

func TestNewKafkaLogWriterRejectsTimeoutBelowOneSecond(t *testing.T) {
	_, err := NewKafkaLogWriter(KafkaConfig{Brokers: "localhost:9092", Topic: kafkaTestTopic})
	require.ErrorContains(t, err, "kafka timeout 0s is below the minimum 1s")

	_, err = NewKafkaLogWriter(KafkaConfig{Brokers: "localhost:9092", Topic: kafkaTestTopic, Timeout: 500 * time.Millisecond})
	require.ErrorContains(t, err, "below the minimum")
}

func TestSplitBrokers(t *testing.T) {
	assert.Equal(t, []string{"a:9092", "b:9092"}, splitBrokers(" a:9092 ,, b:9092 "))
	assert.Empty(t, splitBrokers(""))
}

func newKafkaTestCluster(t *testing.T) *kfake.Cluster {
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, kafkaTestTopic))
	require.NoError(t, err)
	t.Cleanup(cluster.Close)
	return cluster
}

func consumeKafkaTestRecords(t *testing.T, cluster *kfake.Cluster, want int) []*kgo.Record {
	consumer, err := kgo.NewClient(
		kgo.SeedBrokers(cluster.ListenAddrs()...),
		kgo.ConsumeTopics(kafkaTestTopic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
	)
	require.NoError(t, err)
	t.Cleanup(consumer.Close)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var records []*kgo.Record
	for len(records) < want {
		fetches := consumer.PollFetches(ctx)
		require.NoError(t, ctx.Err())
		records = append(records, fetches.Records()...)
	}
	return records
}

func kafkaTestConfig(cluster *kfake.Cluster, timeout time.Duration) KafkaConfig {
	brokers := cluster.ListenAddrs()[0]
	return KafkaConfig{Enabled: true, Brokers: brokers, Topic: kafkaTestTopic, Timeout: timeout}
}

func newKafkaTestClient(t *testing.T, config KafkaConfig) *kgo.Client {
	options := kafkaClientOptions([]string{config.Brokers}, config)
	client, err := kgo.NewClient(options...)
	require.NoError(t, err)
	t.Cleanup(client.Close)
	return client
}

func holdKafkaProduceRequests(t *testing.T, cluster *kfake.Cluster) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	cluster.ControlKey(int16(kmsg.Produce), func(kmsg.Request) (kmsg.Response, error, bool) {
		cluster.KeepControl()
		cluster.SleepControl(func() { <-release })
		return nil, nil, false
	})
}
