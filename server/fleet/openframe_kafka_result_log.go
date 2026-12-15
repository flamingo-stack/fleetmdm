// >>> OPENFRAME(kafka-result-log): per-query Kafka result log sink — openframe/docs/kafka-result-log.md

package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
)

const openframeResultTopicMaxLength = 249

var (
	openframeResultTopicPattern = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)
	errOpenframeResultTopic     = errors.New("openframe_result_topic must be a Kafka topic name: up to 249 of a-z, A-Z, 0-9, '.', '_', '-', and not '.' or '..'")
)

type OpenframeResultLog struct {
	Topic string
	Log   json.RawMessage
}

type OpenframeResultLogWriter interface {
	Write(ctx context.Context, logs []OpenframeResultLog) error
}

func verifyOpenframeResultTopic(topic string) error {
	if topic == "" {
		return nil
	}
	if !isKafkaTopicName(topic) {
		return errOpenframeResultTopic
	}
	return nil
}

func isKafkaTopicName(topic string) bool {
	if len(topic) > openframeResultTopicMaxLength || topic == "." || topic == ".." {
		return false
	}
	return openframeResultTopicPattern.MatchString(topic)
}

// <<< OPENFRAME(kafka-result-log)
