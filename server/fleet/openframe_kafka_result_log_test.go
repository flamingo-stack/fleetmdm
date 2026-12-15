package fleet

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestQueryPayloadVerifiesOpenframeResultTopic(t *testing.T) {
	valid := []string{"", "fleet.osquery.processes", "tenant_7-results", strings.Repeat("a", 249)}
	for _, topic := range valid {
		payload := QueryPayload{OpenframeResultTopic: &topic}
		require.NoError(t, payload.Verify(), topic)
	}

	invalid := []string{".", "..", "has space", "slash/topic", strings.Repeat("a", 250)}
	for _, topic := range invalid {
		payload := QueryPayload{OpenframeResultTopic: &topic}
		require.ErrorIs(t, payload.Verify(), errOpenframeResultTopic, topic)
	}
}

func TestQueryPayloadWithoutOpenframeResultTopicIsValid(t *testing.T) {
	require.NoError(t, (&QueryPayload{}).Verify())
}
