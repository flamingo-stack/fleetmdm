// >>> OPENFRAME(kafka-result-log): per-query Kafka result log sink — openframe/docs/kafka-result-log.md

package main

import (
	"github.com/fleetdm/fleet/v4/server/config"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/logging"
)

func openframeResultLogWriter(cfg config.FleetConfig, initFatal func(err error, msg string)) fleet.OpenframeResultLogWriter {
	if !cfg.Openframe.KafkaResultLog.Enabled {
		return nil
	}

	kafkaConfig := logging.KafkaConfig{
		Brokers:          cfg.Kafka.Brokers,
		Timeout:          cfg.Kafka.Timeout,
		IdempotentWrites: cfg.Kafka.IdempotentWrites,
	}
	writer, err := logging.NewKafkaResultLogWriter(kafkaConfig)
	if err != nil {
		initFatal(err, "initializing openframe kafka result log writer")
		return nil
	}
	return writer
}

// <<< OPENFRAME(kafka-result-log)
