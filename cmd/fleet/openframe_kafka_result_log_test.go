package main

import (
	"testing"
	"time"

	"github.com/fleetdm/fleet/v4/server/config"
	"github.com/fleetdm/fleet/v4/server/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenframeResultLogWriterIsNotCreatedWhenFlagIsOff(t *testing.T) {
	cfg := config.FleetConfig{Kafka: config.KafkaConfig{Brokers: "localhost:9092", Timeout: time.Second}}

	writer := openframeResultLogWriter(cfg, failOnInitFatal(t))

	assert.Nil(t, writer)
}

func TestOpenframeResultLogWriterIsCreatedWhenFlagIsOn(t *testing.T) {
	cfg := kafkaResultLogConfig("localhost:9092")

	writer := openframeResultLogWriter(cfg, failOnInitFatal(t))

	kafkaWriter, isKafka := writer.(*logging.KafkaResultLogWriter)
	require.True(t, isKafka)
	t.Cleanup(kafkaWriter.Close)
}

func TestOpenframeResultLogWriterFailsStartupWithoutBrokers(t *testing.T) {
	cfg := kafkaResultLogConfig("")
	var fatalMessage string

	writer := openframeResultLogWriter(cfg, func(err error, msg string) { fatalMessage = msg })

	assert.Nil(t, writer)
	assert.Equal(t, "initializing openframe kafka result log writer", fatalMessage)
}

func kafkaResultLogConfig(brokers string) config.FleetConfig {
	return config.FleetConfig{
		Kafka: config.KafkaConfig{Brokers: brokers, Timeout: time.Second},
		Openframe: config.OpenframeConfig{
			KafkaResultLog: config.OpenframeKafkaResultLogConfig{Enabled: true},
		},
	}
}

func failOnInitFatal(t *testing.T) func(err error, msg string) {
	return func(err error, msg string) { t.Fatalf("%s: %v", msg, err) }
}
