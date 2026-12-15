package mysql

import (
	"context"
	"testing"

	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/stretchr/testify/require"
)

func TestOpenframeResultTopicQueries(t *testing.T) {
	ds := CreateMySQLDS(t)
	ctx := context.Background()
	const topic = "fleet.osquery.processes"

	routed, err := ds.NewQuery(ctx, &fleet.Query{
		Name:                 "openframe-result-topic-routed",
		Query:                "SELECT 1",
		Saved:                true,
		Logging:              fleet.LoggingDifferential,
		OpenframeResultTopic: topic,
	})
	require.NoError(t, err)
	plain, err := ds.NewQuery(ctx, &fleet.Query{
		Name:    "openframe-result-topic-plain",
		Query:   "SELECT 1",
		Saved:   true,
		Logging: fleet.LoggingSnapshot,
	})
	require.NoError(t, err)

	t.Run("read by id", func(t *testing.T) {
		got, err := ds.Query(ctx, routed.ID)
		require.NoError(t, err)
		require.Equal(t, topic, got.OpenframeResultTopic)

		got, err = ds.Query(ctx, plain.ID)
		require.NoError(t, err)
		require.Empty(t, got.OpenframeResultTopic, "a query without a topic defaults to empty")
	})

	t.Run("read by name for result log routing", func(t *testing.T) {
		got, err := ds.QueryByName(ctx, nil, routed.Name)
		require.NoError(t, err)
		require.Equal(t, topic, got.OpenframeResultTopic)
	})

	t.Run("listed with the topic", func(t *testing.T) {
		queries, _, _, _, err := ds.ListQueries(ctx, fleet.ListQueryOptions{})
		require.NoError(t, err)
		topics := make(map[string]string, len(queries))
		for _, q := range queries {
			topics[q.Name] = q.OpenframeResultTopic
		}
		require.Equal(t, map[string]string{routed.Name: topic, plain.Name: ""}, topics)
	})

	t.Run("updated and cleared", func(t *testing.T) {
		got, err := ds.Query(ctx, plain.ID)
		require.NoError(t, err)
		got.OpenframeResultTopic = "fleet.osquery.users"
		require.NoError(t, ds.SaveQuery(ctx, got, false, false))

		got, err = ds.Query(ctx, plain.ID)
		require.NoError(t, err)
		require.Equal(t, "fleet.osquery.users", got.OpenframeResultTopic)

		got.OpenframeResultTopic = ""
		require.NoError(t, ds.SaveQuery(ctx, got, false, false))

		got, err = ds.Query(ctx, plain.ID)
		require.NoError(t, err)
		require.Empty(t, got.OpenframeResultTopic)
	})
}
