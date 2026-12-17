// OPENFRAME(windows-mdm-tenant)
package service

import (
	"context"
	"testing"
	"time"

	"github.com/fleetdm/fleet/v4/server/datastore/mysql/mysqltest"
	"github.com/fleetdm/fleet/v4/server/fleet"
	microsoft_mdm "github.com/fleetdm/fleet/v4/server/mdm/microsoft"
	"github.com/fleetdm/fleet/v4/server/test"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func TestOpenframeDeleteHostWindowsEnrollment(t *testing.T) {
	ds := mysqltest.CreateMySQLDS(t)
	defer ds.Close()
	require.NoError(t, ds.MigrateOpenframe(t.Context()))

	opts := &TestServerOpts{}
	svc, ctx := newTestService(t, ds, nil, nil, opts)
	opts.ActivityMock.CleanupHostActivitiesFunc = func(context.Context, []uint) error { return nil }

	user, err := ds.NewUser(ctx, &fleet.User{
		Name:       "admin",
		Email:      "openframe-delete-host@example.com",
		GlobalRole: new(fleet.RoleAdmin),
		Password:   []byte("password"),
		Salt:       "salt",
	})
	require.NoError(t, err)
	teamA, err := ds.NewTeam(ctx, &fleet.Team{Name: "openframe-delete-a"})
	require.NoError(t, err)
	teamB, err := ds.NewTeam(ctx, &fleet.Team{Name: "openframe-delete-b"})
	require.NoError(t, err)

	host := func(name string, teamID uint) *fleet.Host {
		h := test.NewHost(t, ds, name, "", name+"-key", name+"-osq", time.Now())
		mysqltest.ExecAdhocSQL(t, ds, func(q sqlx.ExtContext) error {
			_, err := q.ExecContext(ctx, `UPDATE hosts SET uuid = ?, team_id = ?, platform = 'windows' WHERE id = ?`, "uuid-"+name, teamID, h.ID)
			return err
		})
		h.UUID, h.TeamID, h.Platform = "uuid-"+name, &teamID, "windows"
		require.NoError(t, ds.MDMWindowsInsertEnrolledDevice(ctx, &fleet.MDMWindowsEnrolledDevice{
			MDMDeviceID:            "dev-" + name,
			MDMHardwareID:          "hw-" + name,
			MDMDeviceState:         microsoft_mdm.MDMDeviceStateEnrolled,
			MDMDeviceType:          "CIMClient_Windows",
			MDMDeviceName:          "DESKTOP-" + name,
			MDMEnrollType:          "ProgrammaticEnrollment",
			MDMEnrollProtoVersion:  "5.0",
			MDMEnrollClientVersion: "10.0.19045.2965",
			MDMNotInOOBE:           true,
			HostUUID:               h.UUID,
			OpenframeTeamID:        &teamID,
		}))
		return h
	}
	count := func(stmt string, args ...any) int {
		var n int
		mysqltest.ExecAdhocSQL(t, ds, func(q sqlx.ExtContext) error {
			return sqlx.GetContext(ctx, q, &n, stmt, args...)
		})
		return n
	}
	hostExists := func(h *fleet.Host) bool {
		return count(`SELECT COUNT(*) FROM hosts WHERE id = ?`, h.ID) == 1
	}
	enrolled := func(h *fleet.Host) bool {
		return count(`SELECT COUNT(*) FROM mdm_windows_enrollments WHERE host_uuid = ?`, h.UUID) == 1
	}
	tenant := func(teamID uint, shared bool) context.Context {
		c := fleet.NewOpenframeTeamContext(test.UserContext(ctx, user), teamID)
		return context.WithValue(c, openframeSharedModeCtxKey{}, shared)
	}

	hostA := host("a", teamA.ID)
	hostA2 := host("a2", teamA.ID)
	hostB := host("b", teamB.ID)

	err = svc.DeleteHost(tenant(teamA.ID, true), hostB.ID)
	require.True(t, fleet.IsNotFound(err), "tenant A's request does not find tenant B's host: %v", err)
	require.True(t, hostExists(hostB))
	require.True(t, enrolled(hostB), "tenant B's enrollment stays")

	require.NoError(t, svc.DeleteHost(tenant(teamA.ID, true), hostA.ID))
	require.False(t, hostExists(hostA))
	require.False(t, enrolled(hostA), "the deleted host's enrollment is removed")
	require.True(t, enrolled(hostA2), "another host's enrollment stays")
	require.True(t, enrolled(hostB))

	require.NoError(t, svc.DeleteHost(tenant(teamA.ID, false), hostA2.ID))
	require.False(t, hostExists(hostA2))
	require.True(t, enrolled(hostA2), "outside shared mode the enrollment stays as upstream")
}
