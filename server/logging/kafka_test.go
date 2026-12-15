package logging

import (
	"context"
	"encoding/json"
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

const (
	kafkaTestTopic      = "fleet.osquery.processes"
	kafkaOtherTestTopic = "fleet.osquery.listening-ports"
)

func TestKafkaResultLogWriterPublishesEnvelopeKeyedByHost(t *testing.T) {
	cluster := newKafkaTestCluster(t)
	writer := newKafkaTestWriter(t, cluster, 5*time.Second)

	teamID := uint(7)
	ctx := hostctx.NewContext(t.Context(), &fleet.Host{ID: 42, TeamID: &teamID})
	logs := []json.RawMessage{
		json.RawMessage(`{"name":"pack/team-7/processes","diffResults":{"added":[{"path":"/tmp/a"}]}}`),
		json.RawMessage(`{"name":"pack/team-7/processes","diffResults":{"removed":[{"path":"/tmp/b"}]}}`),
	}

	require.NoError(t, writer.Write(ctx, onTopic(kafkaTestTopic, logs...)))

	records := consumeKafkaTestRecords(t, cluster, kafkaTestTopic, len(logs))
	for i, record := range records {
		assert.Equal(t, kafkaTestTopic, record.Topic)
		assert.Equal(t, "42", string(record.Key))
		envelope := decodeKafkaEnvelope(t, record)
		require.NotNil(t, envelope.TeamID)
		require.NotNil(t, envelope.HostID)
		assert.Equal(t, uint(7), *envelope.TeamID)
		assert.Equal(t, uint(42), *envelope.HostID)
		assert.JSONEq(t, string(logs[i]), string(envelope.Log))
	}
}

func TestKafkaResultLogWriterPublishesEachLogToItsTopic(t *testing.T) {
	cluster := newKafkaTestCluster(t)
	writer := newKafkaTestWriter(t, cluster, 5*time.Second)
	ctx := hostctx.NewContext(t.Context(), &fleet.Host{ID: 5})
	processes := json.RawMessage(`{"name":"pack/Global/processes"}`)
	ports := json.RawMessage(`{"name":"pack/Global/listening_ports"}`)

	logs := []fleet.OpenframeResultLog{
		{Topic: kafkaTestTopic, Log: processes},
		{Topic: kafkaOtherTestTopic, Log: ports},
	}
	require.NoError(t, writer.Write(ctx, logs))

	processRecords := consumeKafkaTestRecords(t, cluster, kafkaTestTopic, 1)
	portRecords := consumeKafkaTestRecords(t, cluster, kafkaOtherTestTopic, 1)
	assert.JSONEq(t, string(processes), string(decodeKafkaEnvelope(t, processRecords[0]).Log))
	assert.JSONEq(t, string(ports), string(decodeKafkaEnvelope(t, portRecords[0]).Log))
	assert.Equal(t, "5", string(portRecords[0].Key))
}

func TestKafkaResultLogWriterPinnedTeamWinsOverHostTeam(t *testing.T) {
	cluster := newKafkaTestCluster(t)
	writer := newKafkaTestWriter(t, cluster, 5*time.Second)

	hostTeamID := uint(3)
	ctx := hostctx.NewContext(t.Context(), &fleet.Host{ID: 9, TeamID: &hostTeamID})
	ctx = fleet.NewOpenframeTeamContext(ctx, 11)

	require.NoError(t, writer.Write(ctx, onTopic(kafkaTestTopic, json.RawMessage(`{"name":"q"}`))))

	records := consumeKafkaTestRecords(t, cluster, kafkaTestTopic, 1)
	envelope := decodeKafkaEnvelope(t, records[0])
	require.NotNil(t, envelope.TeamID)
	assert.Equal(t, uint(11), *envelope.TeamID)
}

func TestKafkaResultLogWriterWithoutHostSendsNoKey(t *testing.T) {
	cluster := newKafkaTestCluster(t)
	writer := newKafkaTestWriter(t, cluster, 5*time.Second)

	require.NoError(t, writer.Write(t.Context(), onTopic(kafkaTestTopic, json.RawMessage(`{"name":"q"}`))))

	records := consumeKafkaTestRecords(t, cluster, kafkaTestTopic, 1)
	assert.Nil(t, records[0].Key)
	assert.Nil(t, decodeKafkaEnvelope(t, records[0]).HostID)
}

func TestKafkaResultLogWriterReturnsErrorWhenKafkaIsDown(t *testing.T) {
	cluster := newKafkaTestCluster(t)
	writer := newKafkaTestWriter(t, cluster, time.Second)
	cluster.Close()

	err := writer.Write(t.Context(), onTopic(kafkaTestTopic, json.RawMessage(`{"name":"q"}`)))

	require.Error(t, err)
}

func TestKafkaResultLogWriterFailsInFlightRecordWithinTimeout(t *testing.T) {
	cluster := newKafkaTestCluster(t)
	holdKafkaProduceRequests(t, cluster)
	writer := newKafkaTestWriter(t, cluster, 2*time.Second)

	started := time.Now()
	err := writer.Write(t.Context(), onTopic(kafkaTestTopic, json.RawMessage(`{"name":"q"}`)))
	elapsed := time.Since(started)

	require.Error(t, err)
	assert.Less(t, elapsed, 4*time.Second)
}

func TestKafkaClientDisablesIdempotentWritesByDefault(t *testing.T) {
	client := newKafkaTestClient(t, KafkaConfig{Brokers: "localhost:1", Timeout: 10 * time.Second})

	assert.Equal(t, true, client.OptValue(kgo.DisableIdempotentWrite))
	assert.Equal(t, 10*time.Second, client.OptValue(kgo.RecordDeliveryTimeout))
	assert.Equal(t, 5*time.Second, client.OptValue(kgo.ProduceRequestTimeout))
	assert.Equal(t, 5*time.Second, client.OptValue(kgo.RequestTimeoutOverhead))
}

func TestKafkaClientKeepsIdempotentWritesWhenConfigured(t *testing.T) {
	client := newKafkaTestClient(t, KafkaConfig{Brokers: "localhost:1", Timeout: 10 * time.Second, IdempotentWrites: true})

	assert.Equal(t, false, client.OptValue(kgo.DisableIdempotentWrite))
	assert.Equal(t, 10*time.Second, client.OptValue(kgo.RecordDeliveryTimeout))
}

func TestKafkaResultLogWriterSkipsEmptyBatch(t *testing.T) {
	writer, err := NewKafkaResultLogWriter(KafkaConfig{Brokers: "localhost:1", Timeout: time.Second})
	require.NoError(t, err)
	t.Cleanup(writer.Close)

	require.NoError(t, writer.Write(t.Context(), nil))
}

func TestNewKafkaResultLogWriterRequiresBrokers(t *testing.T) {
	_, err := NewKafkaResultLogWriter(KafkaConfig{Brokers: " , ", Timeout: time.Second})

	require.ErrorContains(t, err, "kafka brokers missing")
}

func TestSplitBrokers(t *testing.T) {
	assert.Equal(t, []string{"a:9092", "b:9092"}, splitBrokers(" a:9092 ,, b:9092 "))
	assert.Empty(t, splitBrokers(""))
}

func onTopic(topic string, logs ...json.RawMessage) []fleet.OpenframeResultLog {
	routed := make([]fleet.OpenframeResultLog, 0, len(logs))
	for _, log := range logs {
		routed = append(routed, fleet.OpenframeResultLog{Topic: topic, Log: log})
	}
	return routed
}

func newKafkaTestCluster(t *testing.T) *kfake.Cluster {
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, kafkaTestTopic, kafkaOtherTestTopic))
	require.NoError(t, err)
	t.Cleanup(cluster.Close)
	return cluster
}

func newKafkaTestWriter(t *testing.T, cluster *kfake.Cluster, timeout time.Duration) *KafkaResultLogWriter {
	brokers := cluster.ListenAddrs()[0]
	writer, err := NewKafkaResultLogWriter(KafkaConfig{Brokers: brokers, Timeout: timeout})
	require.NoError(t, err)
	t.Cleanup(writer.Close)
	return writer
}

func consumeKafkaTestRecords(t *testing.T, cluster *kfake.Cluster, topic string, want int) []*kgo.Record {
	consumer, err := kgo.NewClient(
		kgo.SeedBrokers(cluster.ListenAddrs()...),
		kgo.ConsumeTopics(topic),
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

func decodeKafkaEnvelope(t *testing.T, record *kgo.Record) kafkaEnvelope {
	var envelope kafkaEnvelope
	require.NoError(t, json.Unmarshal(record.Value, &envelope))
	return envelope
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
