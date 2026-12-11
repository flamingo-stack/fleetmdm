// OPENFRAME(windows-profile-hosts)
package mysql

import (
	"context"
	"crypto/md5"
	"fmt"
	"net/http"
	"testing"

	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mdm"
	"github.com/fleetdm/fleet/v4/server/service"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func TestOpenframeWindowsProfileEnrolledHostCount(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	eligible := f.host(t, "count-eligible", "count-eligible", f.teamA.ID)
	foreign := f.host(t, "count-foreign", "count-foreign", f.teamB.ID)
	disabled := f.host(t, "count-disabled", "count-disabled", f.teamA.ID)
	server := f.host(t, "count-server", "count-server", f.teamA.ID)
	linux := f.host(t, "count-linux", "count-linux", f.teamA.ID)
	crossed := f.host(t, "count-crossed", "count-crossed", f.teamA.ID)
	conflicted := f.host(t, "count-conflicted", "count-conflicted", f.teamA.ID)
	_ = f.host(t, "count-clone", conflicted.UUID, f.teamB.ID)

	for _, host := range []*fleet.Host{eligible, foreign, disabled, server, linux, crossed, conflicted} {
		enrollmentTeam := host.TeamID
		if host.ID == crossed.ID {
			enrollmentTeam = &f.teamB.ID
		}
		f.seed(t, "hw-"+host.UUID, "device-"+host.UUID, host.UUID, enrollmentTeam)
		ExecAdhocSQL(t, f.ds, func(q sqlx.ExtContext) error {
			_, err := q.ExecContext(t.Context(), `INSERT INTO host_mdm (host_id, enrolled, is_server) VALUES (?, ?, ?)`,
				host.ID, host.ID != disabled.ID, host.ID == server.ID)
			return err
		})
	}
	ExecAdhocSQL(t, f.ds, func(q sqlx.ExtContext) error {
		_, err := q.ExecContext(t.Context(), `UPDATE hosts SET platform = 'linux' WHERE id = ?`, linux.ID)
		return err
	})
	ctxA := openframePinnedSharedCtx(t.Context(), f.teamA.ID)
	ctxB := openframePinnedSharedCtx(t.Context(), f.teamB.ID)
	ids := []uint{eligible.ID, foreign.ID, disabled.ID, server.ID, linux.ID, crossed.ID, conflicted.ID}
	for id := uint(10000); id <= 11000; id++ {
		ids = append(ids, id)
	}
	ids = append(ids, eligible.ID)

	for _, ctx := range []context.Context{ctxA, ctxB} {
		enrollment, err := f.ds.OpenframeCountEnrolledWindowsProfileHosts(ctx, ids, false)
		require.NoError(t, err)
		require.Equal(t, uint(1), enrollment.Count)
		require.Nil(t, enrollment.HostIDs)
	}
	enrollment, err := f.ds.OpenframeCountEnrolledWindowsProfileHosts(ctxA, ids, true)
	require.NoError(t, err)
	require.Equal(t, fleet.OpenframeWindowsProfileEnrollment{Count: 1, HostIDs: []uint{eligible.ID}}, enrollment)
	enrollment, err = f.ds.OpenframeCountEnrolledWindowsProfileHosts(ctxB, ids, true)
	require.NoError(t, err)
	require.Equal(t, fleet.OpenframeWindowsProfileEnrollment{Count: 1, HostIDs: []uint{foreign.ID}}, enrollment)
	enrollment, err = f.ds.OpenframeCountEnrolledWindowsProfileHosts(ctxA, nil, true)
	require.NoError(t, err)
	require.Equal(t, fleet.OpenframeWindowsProfileEnrollment{HostIDs: []uint{}}, enrollment)
	_, err = f.ds.OpenframeCountEnrolledWindowsProfileHosts(openframeSharedCtx(t.Context()), nil, true)
	require.Error(t, err)
}

func TestOpenframeWindowsProfileRecipientsSkipUnchangedWrites(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	target := f.host(t, "assignment-target", "assignment-target", f.teamA.ID)
	foreign := f.host(t, "assignment-foreign", "assignment-foreign", f.teamB.ID)
	linux := f.host(t, "assignment-linux", "assignment-linux", f.teamA.ID)
	ctx := openframePinnedSharedCtx(t.Context(), f.teamA.ID)
	profile, err := f.ds.OpenframeCreateWindowsProfile(ctx, fleet.MDMWindowsConfigProfile{
		ProfileUUID: "w" + uuid.NewString(),
		Name:        "assignment.profile",
		SyncML:      []byte(`<Replace><Item><Target><LocURI>./Device/Vendor/MSFT/Policy/Config/Camera/AllowCamera</LocURI></Target><Data>0</Data></Item></Replace>`),
	}, []uint{target.ID})
	require.NoError(t, err)

	ExecAdhocSQL(t, f.ds, func(q sqlx.ExtContext) error {
		_, err := q.ExecContext(ctx, `UPDATE hosts SET platform = 'linux' WHERE id = ?`, linux.ID)
		return err
	})
	ExecAdhocSQL(t, f.ds, func(q sqlx.ExtContext) error {
		_, err := q.ExecContext(ctx, fmt.Sprintf(`
			CREATE TRIGGER flag_assignment_write BEFORE DELETE ON openframe_windows_profile_hosts
			FOR EACH ROW BEGIN
				IF OLD.profile_uuid = '%s' THEN
					SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'unchanged assignment deleted';
				END IF;
			END`, profile.ProfileUUID))
		return err
	})
	t.Cleanup(func() {
		ExecAdhocSQL(t, f.ds, func(q sqlx.ExtContext) error {
			_, err := q.ExecContext(context.Background(), `DROP TRIGGER flag_assignment_write`)
			return err
		})
	})

	require.NoError(t, f.ds.OpenframeReplaceWindowsProfileHosts(ctx, profile.ProfileUUID,
		[]uint{foreign.ID, target.ID, linux.ID, target.ID}, 0))
	require.Equal(t, 1, f.count(t, `SELECT COUNT(*) FROM openframe_windows_profile_hosts WHERE profile_uuid = ?`,
		profile.ProfileUUID))
}

func TestOpenframeWindowsProfileAssignmentGenerationFencesLateWrites(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	oldTarget := f.host(t, "assignment-previous", "assignment-previous", f.teamA.ID)
	newTarget := f.host(t, "assignment-current", "assignment-current", f.teamA.ID)
	ctx := openframePinnedSharedCtx(t.Context(), f.teamA.ID)
	foreignCtx := openframePinnedSharedCtx(t.Context(), f.teamB.ID)
	profileUUID := "w" + uuid.NewString()
	_, err := f.ds.OpenframeCreateWindowsProfile(ctx, fleet.MDMWindowsConfigProfile{
		ProfileUUID: profileUUID,
		Name:        "fenced.profile",
		SyncML:      []byte(`<Replace><Item><Target><LocURI>./Device/Vendor/MSFT/Policy/Config/Camera/AllowCamera</LocURI></Target><Data>0</Data></Item></Replace>`),
	}, []uint{oldTarget.ID})
	require.NoError(t, err)

	require.NoError(t, f.ds.OpenframeReplaceWindowsProfileHosts(ctx, profileUUID, []uint{newTarget.ID}, 11))
	require.NoError(t, f.ds.OpenframeReplaceWindowsProfileHosts(ctx, profileUUID, []uint{oldTarget.ID}, 11))
	require.Equal(t, 1, f.count(t, `SELECT COUNT(*) FROM openframe_windows_profile_hosts
		WHERE profile_uuid = ? AND host_id = ?`, profileUUID, newTarget.ID))
	require.NoError(t, f.ds.OpenframeReplaceWindowsProfileHosts(ctx, profileUUID, []uint{newTarget.ID}, 12))

	assertGenerationConflict := func(staleGeneration int64) {
		var conflict *fleet.ConflictError
		err := f.ds.OpenframeReplaceWindowsProfileHosts(ctx, profileUUID, []uint{oldTarget.ID}, staleGeneration)
		require.ErrorAs(t, err, &conflict, "generation %d", staleGeneration)
		require.Equal(t, http.StatusConflict, conflict.StatusCode())
	}
	for _, staleGeneration := range []int64{0, 10, 11} {
		assertGenerationConflict(staleGeneration)
	}
	err = f.ds.OpenframeReplaceWindowsProfileHosts(foreignCtx, profileUUID, nil, 13)
	require.True(t, fleet.IsNotFound(err), "%v", err)
	var recipients []uint
	require.NoError(t, sqlx.SelectContext(ctx, f.ds.writer(ctx), &recipients,
		`SELECT host_id FROM openframe_windows_profile_hosts WHERE profile_uuid = ?`, profileUUID))
	require.Equal(t, []uint{newTarget.ID}, recipients)
	require.Equal(t, 12, f.count(t, `SELECT assignment_generation FROM mdm_windows_configuration_profiles WHERE profile_uuid = ?`,
		profileUUID))
}

func TestOpenframeWindowsProfileAssignmentGenerationFailureRollsBackRecipients(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	oldTarget := f.host(t, "rollback-previous", "rollback-previous", f.teamA.ID)
	newTarget := f.host(t, "rollback-current", "rollback-current", f.teamA.ID)
	ctx := openframePinnedSharedCtx(t.Context(), f.teamA.ID)
	profileUUID := "w" + uuid.NewString()
	_, err := f.ds.OpenframeCreateWindowsProfile(ctx, fleet.MDMWindowsConfigProfile{
		ProfileUUID: profileUUID,
		Name:        "rollback.profile",
		SyncML:      []byte(`<Replace><Item><Target><LocURI>./Device/Vendor/MSFT/Policy/Config/Camera/AllowCamera</LocURI></Target><Data>0</Data></Item></Replace>`),
	}, []uint{oldTarget.ID})
	require.NoError(t, err)
	ExecAdhocSQL(t, f.ds, func(q sqlx.ExtContext) error {
		_, err := q.ExecContext(ctx, fmt.Sprintf(`
			CREATE TRIGGER flag_assignment_generation BEFORE UPDATE ON mdm_windows_configuration_profiles
			FOR EACH ROW BEGIN
				IF OLD.profile_uuid = '%s' AND NEW.assignment_generation > OLD.assignment_generation THEN
					SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'generation failed to advance';
				END IF;
			END`, profileUUID))
		return err
	})
	t.Cleanup(func() {
		ExecAdhocSQL(t, f.ds, func(q sqlx.ExtContext) error {
			_, err := q.ExecContext(context.Background(), `DROP TRIGGER flag_assignment_generation`)
			return err
		})
	})

	err = f.ds.OpenframeReplaceWindowsProfileHosts(ctx, profileUUID, []uint{newTarget.ID}, 1)

	require.ErrorContains(t, err, "generation failed to advance")
	var recipients []uint
	require.NoError(t, sqlx.SelectContext(ctx, f.ds.writer(ctx), &recipients,
		`SELECT host_id FROM openframe_windows_profile_hosts WHERE profile_uuid = ?`, profileUUID))
	require.Equal(t, []uint{oldTarget.ID}, recipients)
	require.Zero(t, f.count(t, `SELECT assignment_generation FROM mdm_windows_configuration_profiles WHERE profile_uuid = ?`,
		profileUUID))
}

func TestOpenframeWindowsProfileDelayedCreateCannotResurrectDeletedProfile(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	target := f.host(t, "delayed-create-target", "delayed-create-target", f.teamA.ID)
	ctx := openframePinnedSharedCtx(t.Context(), f.teamA.ID)
	profile := fleet.MDMWindowsConfigProfile{
		ProfileUUID: "w" + uuid.NewString(),
		Name:        "delayed.profile",
		SyncML:      []byte(`<Replace><Item><Target><LocURI>./Device/Vendor/MSFT/Policy/Config/Camera/AllowCamera</LocURI></Target><Data>0</Data></Item></Replace>`),
	}
	_, err := f.ds.GetMDMWindowsConfigProfile(ctx, profile.ProfileUUID)
	require.True(t, fleet.IsNotFound(err), "%v", err)
	_, err = f.ds.OpenframeCreateWindowsProfile(ctx, profile, []uint{target.ID})
	require.NoError(t, err)
	require.NoError(t, f.ds.DeleteMDMWindowsConfigProfile(ctx, profile.ProfileUUID))
	require.NoError(t, f.ds.CleanupWindowsMDMPendingDeleteProfiles(ctx))
	require.Zero(t, f.count(t, `SELECT COUNT(*) FROM mdm_windows_configuration_profiles_pending_delete
		WHERE profile_uuid = ?`, profile.ProfileUUID))

	_, err = f.ds.OpenframeCreateWindowsProfile(ctx, profile, []uint{target.ID})

	var conflict *existsError
	require.ErrorAs(t, err, &conflict)
	_, err = f.ds.GetMDMWindowsConfigProfile(ctx, profile.ProfileUUID)
	require.True(t, fleet.IsNotFound(err), "%v", err)
	require.Zero(t, f.count(t, `SELECT COUNT(*) FROM openframe_windows_profile_hosts
		WHERE profile_uuid = ?`, profile.ProfileUUID))
	profile.ProfileUUID = "w" + uuid.NewString()
	_, err = f.ds.OpenframeCreateWindowsProfile(ctx, profile, []uint{target.ID})
	require.NoError(t, err, "a new profile may use the deleted profile's name")
}

func TestOpenframeWindowsProfileDeleteRetainsUUIDOfUnclaimedProfile(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := openframePinnedSharedCtx(t.Context(), f.teamA.ID)
	profile, err := f.ds.NewMDMWindowsConfigProfile(ctx, fleet.MDMWindowsConfigProfile{
		TeamID: &f.teamA.ID,
		Name:   "pre-claim.profile",
		SyncML: []byte(`<Replace><Item><Target><LocURI>./Device/Vendor/MSFT/Policy/Config/Camera/AllowCamera</LocURI></Target><Data>0</Data></Item></Replace>`),
	}, nil)
	require.NoError(t, err)
	require.Zero(t, f.count(t, `SELECT COUNT(*) FROM openframe_windows_profile_identities
		WHERE profile_uuid = ?`, profile.ProfileUUID))

	require.NoError(t, f.ds.DeleteMDMWindowsConfigProfile(ctx, profile.ProfileUUID))
	require.NoError(t, f.ds.CleanupWindowsMDMPendingDeleteProfiles(ctx))
	_, err = f.ds.OpenframeCreateWindowsProfile(ctx, *profile, nil)

	var conflict *existsError
	require.ErrorAs(t, err, &conflict)
	_, err = f.ds.GetMDMWindowsConfigProfile(ctx, profile.ProfileUUID)
	require.True(t, fleet.IsNotFound(err), "%v", err)
}

func TestOpenframeWindowsProfileFailedCreateCanRetryTheSameUUID(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	target := f.host(t, "failed-create-target", "failed-create-target", f.teamA.ID)
	ctx := openframePinnedSharedCtx(t.Context(), f.teamA.ID)
	profile := fleet.MDMWindowsConfigProfile{
		ProfileUUID: "w" + uuid.NewString(),
		Name:        "retry.profile",
		SyncML:      []byte(`<Replace><Item><Target><LocURI>./Device/Vendor/MSFT/Policy/Config/Camera/AllowCamera</LocURI></Target><Data>0</Data></Item></Replace>`),
	}
	ExecAdhocSQL(t, f.ds, func(q sqlx.ExtContext) error {
		_, err := q.ExecContext(ctx, `
			CREATE TRIGGER fail_profile_create BEFORE INSERT ON openframe_windows_profile_hosts
			FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'creating recipients failed'`)
		return err
	})
	_, err := f.ds.OpenframeCreateWindowsProfile(ctx, profile, []uint{target.ID})
	require.ErrorContains(t, err, "creating recipients failed")
	_, err = f.ds.GetMDMWindowsConfigProfile(ctx, profile.ProfileUUID)
	require.True(t, fleet.IsNotFound(err), "%v", err)
	ExecAdhocSQL(t, f.ds, func(q sqlx.ExtContext) error {
		_, err := q.ExecContext(ctx, `DROP TRIGGER fail_profile_create`)
		return err
	})

	created, err := f.ds.OpenframeCreateWindowsProfile(ctx, profile, []uint{target.ID})

	require.NoError(t, err)
	require.Equal(t, profile.ProfileUUID, created.ProfileUUID)
	require.Equal(t, 1, f.count(t, `SELECT COUNT(*) FROM openframe_windows_profile_hosts
		WHERE profile_uuid = ? AND host_id = ?`, profile.ProfileUUID, target.ID))
}

func TestOpenframeWindowsProfileRecipientsAndStatus(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	hostA := f.host(t, "profile-a", "profile-uuid-a", f.teamA.ID)
	otherA := f.host(t, "profile-a2", "profile-uuid-a2", f.teamA.ID)
	hostB := f.host(t, "profile-b", "profile-uuid-b", f.teamB.ID)
	for _, host := range []*fleet.Host{hostA, otherA, hostB} {
		f.enroll(t, "hw-"+host.UUID, "device-"+host.UUID, host.UUID, host.TeamID)
		ExecAdhocSQL(t, f.ds, func(q sqlx.ExtContext) error {
			_, err := q.ExecContext(t.Context(), `INSERT INTO host_mdm (host_id, enrolled, is_server) VALUES (?, 1, 0)
				ON DUPLICATE KEY UPDATE enrolled = 1, is_server = 0`, host.ID)
			return err
		})
	}
	ctxA := openframePinnedSharedCtx(t.Context(), f.teamA.ID)
	ctxB := openframePinnedSharedCtx(t.Context(), f.teamB.ID)
	reconcileCtx := openframeSharedCtx(t.Context())
	requestID := "w" + uuid.NewString()
	profile, err := f.ds.OpenframeCreateWindowsProfile(ctxA, fleet.MDMWindowsConfigProfile{
		ProfileUUID: requestID, Name: "customer/device.profile",
		SyncML: []byte(`<Replace><Item><Target><LocURI>./Device/Vendor/MSFT/Policy/Config/Camera/AllowCamera</LocURI></Target><Data>0</Data></Item></Replace>`),
	}, []uint{hostA.ID, hostA.ID, hostB.ID})
	require.NoError(t, err)
	require.Equal(t, requestID, profile.ProfileUUID)

	profiles, err := f.ds.OpenframeListWindowsProfiles(ctxB)
	require.NoError(t, err)
	require.Empty(t, profiles)
	for _, err := range []error{
		f.ds.OpenframeReplaceWindowsProfileHosts(ctxB, requestID, []uint{hostB.ID}, 0),
		f.ds.OpenframeResendWindowsProfile(ctxB, requestID, hostB.ID),
		f.ds.DeleteMDMWindowsConfigProfile(ctxB, requestID),
	} {
		require.True(t, fleet.IsNotFound(err), "%v", err)
	}
	_, err = f.ds.GetMDMWindowsConfigProfile(ctxB, requestID)
	require.True(t, fleet.IsNotFound(err), "%v", err)
	_, err = f.ds.OpenframeListWindowsProfileStatus(ctxB, requestID)
	require.True(t, fleet.IsNotFound(err), "%v", err)

	loaded, err := f.ds.ListWindowsProfilesForReconcileByTeam(ctxA, f.teamA.ID, hostA.ID, otherA.ID)
	require.NoError(t, err)
	require.Len(t, loaded, 1)
	require.True(t, loaded[0].RequireTargetHosts)
	require.Equal(t, map[uint]struct{}{hostA.ID: {}}, loaded[0].TargetHostIDs)
	statuses, err := f.ds.OpenframeListWindowsProfileStatus(ctxA, requestID)
	require.NoError(t, err)
	require.Equal(t, []fleet.OpenframeWindowsProfileHostStatus{
		{HostID: hostA.ID, HostUUID: hostA.UUID, Status: fleet.MDMDeliveryPending},
	}, statuses)
	require.True(t, fleet.IsNotFound(f.ds.OpenframeResendWindowsProfile(ctxA, requestID, hostB.ID)))
	var conflict interface{ Status() int }
	require.ErrorAs(t, f.ds.OpenframeResendWindowsProfile(ctxA, requestID, hostA.ID), &conflict)
	require.Equal(t, http.StatusConflict, conflict.Status())

	makeInstall := func(hostUUID, commandUUID string) *fleet.MDMWindowsBulkUpsertHostProfilePayload {
		return &fleet.MDMWindowsBulkUpsertHostProfilePayload{
			ProfileUUID: requestID, ProfileName: profile.Name, HostUUID: hostUUID, CommandUUID: commandUUID,
			OperationType: fleet.MDMOperationTypeInstall, Status: &fleet.MDMDeliveryPending, Checksum: loaded[0].Checksum,
		}
	}
	enableWindowsMDMForReconcileTest(reconcileCtx, t, f.ds)
	require.NoError(t, service.ReconcileWindowsProfiles(reconcileCtx, f.ds, f.ds.logger))
	var commandID string
	require.NoError(t, sqlx.GetContext(t.Context(), f.ds.reader(t.Context()), &commandID,
		`SELECT command_uuid FROM host_mdm_windows_profiles WHERE profile_uuid = ?`, requestID))
	cmd := &fleet.MDMWindowsCommand{CommandUUID: commandID}
	require.Equal(t, 1, f.count(t, `SELECT COUNT(*) FROM windows_mdm_command_queue WHERE command_uuid = ?`, commandID))
	require.Equal(t, 1, f.count(t, `SELECT COUNT(*) FROM host_mdm_windows_profiles
		WHERE command_uuid = ? AND team_id = ? AND host_id = ?`, commandID, f.teamA.ID, hostA.ID))

	require.NoError(t, f.ds.OpenframeReplaceWindowsProfileHosts(ctxA, requestID, nil, 0))
	require.Zero(t, f.count(t, `SELECT COUNT(*) FROM windows_mdm_command_queue WHERE command_uuid = ?`, commandID))
	staleFallback := &fleet.MDMWindowsCommand{CommandUUID: uuid.NewString(), RawCommand: profile.SyncML}
	require.NoError(t, f.ds.ResendWindowsMDMCommand(ctxA, "device-"+hostA.UUID, staleFallback, cmd))
	require.Zero(t, f.count(t, `SELECT COUNT(*) FROM windows_mdm_command_queue WHERE command_uuid = ?`, staleFallback.CommandUUID))

	require.NoError(t, f.ds.OpenframeReplaceWindowsProfileHosts(ctxA, requestID, []uint{hostA.ID}, 0))
	const cameraURI = "./Device/Vendor/MSFT/Policy/Config/Camera/AllowCamera"
	const clipboardURI = "./Device/Vendor/MSFT/Policy/Config/Experience/AllowClipboardHistory"
	freshID, acceptedID, refusedID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	fresh := &fleet.MDMWindowsCommand{CommandUUID: freshID, RawCommand: []byte(fmt.Sprintf(`
		<Atomic><CmdID>%s</CmdID>
			<Replace><CmdID>%s</CmdID><Item><Target><LocURI>%s</LocURI></Target><Data>0</Data></Item></Replace>
			<Replace><CmdID>%s</CmdID><Item><Target><LocURI>%s</LocURI></Target><Data>0</Data></Item></Replace>
		</Atomic>`, freshID, acceptedID, clipboardURI, refusedID, cameraURI))}
	require.NoError(t, f.ds.MDMWindowsInsertCommandAndUpsertHostProfilesForHosts(reconcileCtx, []string{hostA.UUID}, fresh,
		[]*fleet.MDMWindowsBulkUpsertHostProfilePayload{makeInstall(hostA.UUID, fresh.CommandUUID)}))
	require.Equal(t, 1, f.count(t, `SELECT COUNT(*) FROM windows_mdm_command_queue WHERE command_uuid = ?`, fresh.CommandUUID))

	ExecAdhocSQL(t, f.ds, func(q sqlx.ExtContext) error {
		_, err := q.ExecContext(t.Context(), `UPDATE host_mdm_windows_profiles SET retries = ?
			WHERE host_id = ? AND profile_uuid = ?`, mdm.MaxWindowsProfileRetries, hostA.ID, requestID)
		return err
	})
	for _, host := range []*fleet.Host{hostB, hostA} {
		enrollment, err := f.ds.MDMWindowsGetEnrolledDeviceWithDeviceID(reconcileCtx, "device-"+host.UUID)
		require.NoError(t, err)
		response := createResponseAsEnrichedSyncML(t, enrollment, []enrichResponseEntry{
			{Type: "Atomic", StatusCode: 500, UUID: freshID},
			{Type: "Replace", StatusCode: 200, UUID: acceptedID},
			{Type: "Replace", StatusCode: 500, UUID: refusedID},
		})
		_, err = f.ds.MDMWindowsSaveResponse(reconcileCtx, enrollment, response, nil)
		require.NoError(t, err)
		if host.ID == hostB.ID {
			got, err := f.ds.OpenframeListWindowsProfileStatus(ctxA, requestID)
			require.NoError(t, err)
			require.Equal(t, []fleet.OpenframeWindowsProfileHostStatus{
				{HostID: hostA.ID, HostUUID: hostA.UUID, Status: fleet.MDMDeliveryPending},
			}, got)
		}
	}
	statuses, err = f.ds.OpenframeListWindowsProfileStatus(ctxA, requestID)
	require.NoError(t, err)
	require.Equal(t, []fleet.OpenframeWindowsProfileHostStatus{
		{HostID: hostA.ID, HostUUID: hostA.UUID, Status: fleet.MDMDeliveryFailed,
			Detail: cameraURI + ": status 500, " + clipboardURI + ": status 200"},
	}, statuses)

	require.NoError(t, f.ds.OpenframeReplaceWindowsProfileHosts(ctxA, requestID, []uint{hostA.ID, otherA.ID}, 0))
	require.NoError(t, f.ds.OpenframeResendWindowsProfile(ctxA, requestID, hostA.ID))
	require.ErrorAs(t, f.ds.OpenframeResendWindowsProfile(ctxA, requestID, hostA.ID), &conflict)
	require.Equal(t, http.StatusConflict, conflict.Status())

	require.NoError(t, f.ds.OpenframeReplaceWindowsProfileHosts(ctxA, requestID, nil, 0))
	staleCmd := &fleet.MDMWindowsCommand{CommandUUID: uuid.NewString(), RawCommand: profile.SyncML}
	require.NoError(t, f.ds.MDMWindowsInsertCommandAndUpsertHostProfilesForHosts(reconcileCtx, []string{hostA.UUID}, staleCmd,
		[]*fleet.MDMWindowsBulkUpsertHostProfilePayload{makeInstall(hostA.UUID, staleCmd.CommandUUID)}))
	require.Zero(t, f.count(t, `SELECT COUNT(*) FROM windows_mdm_command_queue WHERE command_uuid = ?`, staleCmd.CommandUUID))
	require.NoError(t, f.ds.DeleteMDMWindowsConfigProfile(ctxA, requestID))
	_, err = f.ds.GetMDMWindowsConfigProfile(ctxA, requestID)
	require.True(t, fleet.IsNotFound(err), "%v", err)
	require.Zero(t, f.count(t, `SELECT COUNT(*) FROM openframe_windows_profile_hosts WHERE profile_uuid = ?`, requestID))
}

func TestOpenframeWindowsProfileAssignmentsRemovedOnHostLifecycle(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	removed := f.host(t, "deleted-windows-profile", "deleted-windows-profile", f.teamA.ID)
	moved := f.host(t, "moved-windows-profile", "moved-windows-profile", f.teamA.ID)
	for _, host := range []*fleet.Host{removed, moved} {
		f.enroll(t, "hw-"+host.UUID, "device-"+host.UUID, host.UUID, host.TeamID)
		ExecAdhocSQL(t, f.ds, func(q sqlx.ExtContext) error {
			_, err := q.ExecContext(t.Context(), `INSERT INTO host_mdm (host_id, enrolled, is_server) VALUES (?, 1, 0)`, host.ID)
			return err
		})
	}
	ctxA := openframePinnedSharedCtx(t.Context(), f.teamA.ID)
	profile, err := f.ds.OpenframeCreateWindowsProfile(ctxA, fleet.MDMWindowsConfigProfile{
		Name: "profile", SyncML: []byte("<Replace/>"),
	}, []uint{removed.ID, moved.ID})
	require.NoError(t, err)
	require.Equal(t, 2, f.count(t, `SELECT COUNT(*) FROM openframe_windows_profile_hosts WHERE profile_uuid = ?`, profile.ProfileUUID))
	commandID := uuid.NewString()
	var payloads []*fleet.MDMWindowsBulkUpsertHostProfilePayload
	for _, host := range []*fleet.Host{removed, moved} {
		payloads = append(payloads, &fleet.MDMWindowsBulkUpsertHostProfilePayload{
			ProfileUUID: profile.ProfileUUID, ProfileName: profile.Name, HostUUID: host.UUID, CommandUUID: commandID,
			OperationType: fleet.MDMOperationTypeInstall, Status: &fleet.MDMDeliveryPending, Checksum: make([]byte, md5.Size),
		})
	}
	require.NoError(t, f.ds.MDMWindowsInsertCommandAndUpsertHostProfilesForHosts(ctxA,
		[]string{removed.UUID, moved.UUID}, &fleet.MDMWindowsCommand{CommandUUID: commandID, RawCommand: profile.SyncML}, payloads))
	require.Equal(t, 2, f.count(t, `SELECT COUNT(*) FROM windows_mdm_command_queue WHERE command_uuid = ?`, commandID))
	require.NoError(t, f.ds.DeleteHost(ctxA, removed.ID))
	require.NoError(t, f.ds.AddHostsToTeam(openframeSharedCtx(t.Context()), &fleet.AddHostsToTeamParams{
		TeamID: &f.teamB.ID, HostIDs: []uint{moved.ID}, BatchSize: 1,
	}))
	require.Zero(t, f.count(t, `SELECT COUNT(*) FROM openframe_windows_profile_hosts WHERE profile_uuid = ?`, profile.ProfileUUID))
	require.Zero(t, f.count(t, `SELECT COUNT(*) FROM windows_mdm_command_queue WHERE command_uuid = ?`, commandID))
	require.Zero(t, f.count(t, `SELECT COUNT(*) FROM host_mdm_windows_profiles WHERE profile_uuid = ?`, profile.ProfileUUID))
}

func TestOpenframeWindowsProfileOverlappingRemovalFollowsLatestAssignment(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	host := f.host(t, "overlap-profile-host", "overlap-profile-host", f.teamA.ID)
	f.enroll(t, "overlap-hw", "overlap-device", host.UUID, host.TeamID)
	ExecAdhocSQL(t, f.ds, func(q sqlx.ExtContext) error {
		_, err := q.ExecContext(t.Context(), `INSERT INTO host_mdm (host_id, enrolled, is_server) VALUES (?, 1, 0)`, host.ID)
		return err
	})
	ctx := openframePinnedSharedCtx(t.Context(), f.teamA.ID)
	xml := []byte(`<Replace><Item><Target><LocURI>./Device/Vendor/MSFT/Policy/Config/Camera/AllowCamera</LocURI></Target><Data>0</Data></Item></Replace>`)
	profile, err := f.ds.OpenframeCreateWindowsProfile(ctx, fleet.MDMWindowsConfigProfile{Name: "original", SyncML: xml}, []uint{host.ID})
	require.NoError(t, err)
	installID := uuid.NewString()
	require.NoError(t, f.ds.MDMWindowsInsertCommandAndUpsertHostProfilesForHosts(ctx, []string{host.UUID},
		&fleet.MDMWindowsCommand{CommandUUID: installID, RawCommand: xml},
		[]*fleet.MDMWindowsBulkUpsertHostProfilePayload{{
			ProfileUUID: profile.ProfileUUID, HostUUID: host.UUID, CommandUUID: installID,
			ProfileName: profile.Name, OperationType: fleet.MDMOperationTypeInstall, Status: &fleet.MDMDeliveryPending,
			Checksum: make([]byte, md5.Size),
		}}))
	require.NoError(t, f.ds.OpenframeReplaceWindowsProfileHosts(ctx, profile.ProfileUUID, nil, 0))
	queueRemove := func() string {
		commandID := uuid.NewString()
		cmd, err := fleet.BuildDeleteCommandFromProfileBytes(xml, commandID, profile.ProfileUUID)
		require.NoError(t, err)
		require.NotNil(t, cmd)
		require.NoError(t, f.ds.MDMWindowsInsertCommandAndUpsertHostProfilesForHosts(ctx, []string{host.UUID}, cmd,
			[]*fleet.MDMWindowsBulkUpsertHostProfilePayload{{
				ProfileUUID: profile.ProfileUUID, HostUUID: host.UUID, CommandUUID: commandID,
				ProfileName: profile.Name, OperationType: fleet.MDMOperationTypeRemove, Status: &fleet.MDMDeliveryPending,
				Checksum: make([]byte, md5.Size),
			}}))
		return commandID
	}
	oldRemoval := queueRemove()
	require.Equal(t, 1, f.count(t, `SELECT COUNT(*) FROM windows_mdm_command_queue WHERE command_uuid = ?`, oldRemoval))

	protecting, err := f.ds.OpenframeCreateWindowsProfile(ctx, fleet.MDMWindowsConfigProfile{Name: "protector", SyncML: xml}, []uint{host.ID})
	require.NoError(t, err)
	require.Zero(t, f.count(t, `SELECT COUNT(*) FROM windows_mdm_command_queue WHERE command_uuid = ?`, oldRemoval))
	require.Zero(t, f.count(t, `SELECT COUNT(*) FROM windows_mdm_command_queue WHERE command_uuid = ?`, queueRemove()),
		"a reconciler using the old assignment snapshot cannot queue a delete")
	cmd, err := fleet.BuildDeleteCommandFromProfileBytes(xml, uuid.NewString(), profile.ProfileUUID,
		map[string]struct{}{fleet.ExtractLocURIsFromProfileBytes(protecting.SyncML)[0]: {}})
	require.NoError(t, err)
	require.Nil(t, cmd)
	require.NoError(t, f.ds.BulkDeleteMDMWindowsHostsConfigProfiles(ctx, []*fleet.MDMWindowsProfilePayload{{
		ProfileUUID: profile.ProfileUUID, HostUUID: host.UUID, CommandUUID: oldRemoval,
	}}))
	require.Zero(t, f.count(t, `SELECT COUNT(*) FROM host_mdm_windows_profiles WHERE profile_uuid = ?`, profile.ProfileUUID))
}
