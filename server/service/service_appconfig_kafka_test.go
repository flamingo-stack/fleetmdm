package service

import (
	"context"
	"testing"

	"github.com/fleetdm/fleet/v4/server/config"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mock"
	"github.com/fleetdm/fleet/v4/server/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoggingConfigDescribesKafkaPluginWhenFlagIsOn(t *testing.T) {
	cfg := testKafkaResultLogConfig(true)
	svc, _ := newTestServiceWithConfig(t, new(mock.Store), cfg, nil, nil)

	logging, err := svc.LoggingConfig(test.UserContext(context.Background(), test.UserAdmin))

	require.NoError(t, err)
	assert.Equal(t, fleet.LoggingPlugin{
		Plugin: "kafka",
		Config: fleet.KafkaConfig{Brokers: "kafka:9092", ResultTopic: "fleet.osquery.results"},
	}, logging.Result)
	assert.Equal(t, "filesystem", logging.Status.Plugin)
}

func TestLoggingConfigRejectsKafkaPluginWhenFlagIsOff(t *testing.T) {
	cfg := testKafkaResultLogConfig(false)
	svc, _ := newTestServiceWithConfig(t, new(mock.Store), cfg, nil, nil)

	logging, err := svc.LoggingConfig(test.UserContext(context.Background(), test.UserAdmin))

	require.ErrorContains(t, err, "unrecognized logging plugin: kafka")
	assert.Nil(t, logging)
}

func testKafkaResultLogConfig(enabled bool) config.FleetConfig {
	c := config.TestConfig()
	c.Osquery.ResultLogPlugin = "kafka"
	c.Kafka.Brokers = "kafka:9092"
	c.Kafka.ResultTopic = "fleet.osquery.results"
	c.Openframe.KafkaResultLog.Enabled = enabled
	return c
}
