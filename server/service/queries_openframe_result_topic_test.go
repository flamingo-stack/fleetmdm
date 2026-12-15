package service

import (
	"context"
	"testing"

	activity_api "github.com/fleetdm/fleet/v4/server/activity/api"
	"github.com/fleetdm/fleet/v4/server/contexts/viewer"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const queryResultTopic = "fleet.osquery.processes"

func TestNewQueryStoresOpenframeResultTopic(t *testing.T) {
	ds := new(mock.Store)
	var created *fleet.Query
	ds.NewQueryFunc = func(ctx context.Context, query *fleet.Query, opts ...fleet.OptionalArg) (*fleet.Query, error) {
		created = query
		return query, nil
	}
	svc, ctx := newResultTopicQueryService(t, ds)

	query, err := svc.NewQuery(ctx, fleet.QueryPayload{
		Name:                 new("processes"),
		Query:                new("SELECT * FROM processes"),
		OpenframeResultTopic: new(queryResultTopic),
	})

	require.NoError(t, err)
	assert.Equal(t, queryResultTopic, created.OpenframeResultTopic)
	assert.Equal(t, queryResultTopic, query.OpenframeResultTopic)
}

func TestModifyQueryStoresOpenframeResultTopic(t *testing.T) {
	saved := modifyResultTopicQuery(t, "", fleet.QueryPayload{OpenframeResultTopic: new(queryResultTopic)})

	assert.Equal(t, queryResultTopic, saved.OpenframeResultTopic)
}

func TestModifyQueryClearsOpenframeResultTopic(t *testing.T) {
	saved := modifyResultTopicQuery(t, queryResultTopic, fleet.QueryPayload{OpenframeResultTopic: new("")})

	assert.Empty(t, saved.OpenframeResultTopic)
}

func TestModifyQueryKeepsOpenframeResultTopicWhenOmitted(t *testing.T) {
	saved := modifyResultTopicQuery(t, queryResultTopic, fleet.QueryPayload{Description: new("changed")})

	assert.Equal(t, queryResultTopic, saved.OpenframeResultTopic)
}

func TestModifyQueryRejectsInvalidOpenframeResultTopic(t *testing.T) {
	ds := new(mock.Store)
	ds.QueryFunc = func(ctx context.Context, id uint) (*fleet.Query, error) {
		return &fleet.Query{ID: id, Name: "processes", Query: "SELECT 1", Saved: true}, nil
	}
	svc, ctx := newResultTopicQueryService(t, ds)

	_, err := svc.ModifyQuery(ctx, 1, fleet.QueryPayload{OpenframeResultTopic: new("not a topic")})

	require.ErrorContains(t, err, "openframe_result_topic")
	assert.False(t, ds.SaveQueryFuncInvoked)
}

func modifyResultTopicQuery(t *testing.T, currentTopic string, payload fleet.QueryPayload) *fleet.Query {
	ds := new(mock.Store)
	ds.QueryFunc = func(ctx context.Context, id uint) (*fleet.Query, error) {
		return &fleet.Query{ID: id, Name: "processes", Query: "SELECT 1", Saved: true, OpenframeResultTopic: currentTopic}, nil
	}
	var saved *fleet.Query
	ds.SaveQueryFunc = func(ctx context.Context, query *fleet.Query, shouldDiscardResults bool, shouldDeleteStats bool) error {
		saved = query
		return nil
	}
	svc, ctx := newResultTopicQueryService(t, ds)

	_, err := svc.ModifyQuery(ctx, 1, payload)

	require.NoError(t, err)
	return saved
}

func newResultTopicQueryService(t *testing.T, ds *mock.Store) (fleet.Service, context.Context) {
	ds.AppConfigFunc = func(ctx context.Context) (*fleet.AppConfig, error) {
		return &fleet.AppConfig{}, nil
	}
	opts := &TestServerOpts{}
	svc, ctx := newTestService(t, ds, nil, nil, opts)
	opts.ActivityMock.NewActivityFunc = func(_ context.Context, _ *activity_api.User, _ activity_api.ActivityDetails) error {
		return nil
	}
	admin := &fleet.User{ID: 1, GlobalRole: new(fleet.RoleAdmin)}
	return svc, viewer.NewContext(ctx, viewer.Viewer{User: admin})
}
