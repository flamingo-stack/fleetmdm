// OPENFRAME(macos-disk-encryption)
package mysql

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mdm/apple/mobileconfig"
	"github.com/stretchr/testify/require"
)

func (f *openframeWindowsMDMFixture) requireFileVault(t *testing.T, teamID uint, required bool, hosts ...*fleet.Host) {
	ids := make([]uint, 0, len(hosts))
	for _, h := range hosts {
		ids = append(ids, h.ID)
	}
	n, err := f.ds.OpenframeSetHostsDiskEncryption(openframeDiskEncryptionCtx(t.Context(), teamID), ids, required)
	require.NoError(t, err)
	require.EqualValues(t, len(hosts), n)
}

func (f *openframeWindowsMDMFixture) fileVaultProfile(t *testing.T, teamID uint) {
	profile := &fleet.MDMAppleConfigProfile{
		TeamID: &teamID, Identifier: mobileconfig.FleetFileVaultPayloadIdentifier, Name: "Disk encryption",
		Scope: fleet.PayloadScopeSystem, Mobileconfig: []byte("<?xml"),
	}
	require.NoError(t, f.ds.BulkUpsertMDMAppleConfigProfiles(t.Context(), []*fleet.MDMAppleConfigProfile{profile}))
}

func (f *openframeWindowsMDMFixture) fileVaultStatus(t *testing.T, h *fleet.Host, operation fleet.MDMOperationType, status *fleet.MDMDeliveryStatus, detail string) {
	f.exec(t, `DELETE FROM host_mdm_apple_profiles WHERE host_uuid = ?`, h.UUID)
	f.exec(t, `INSERT INTO host_mdm_apple_profiles
		(host_uuid, profile_uuid, profile_identifier, profile_name, command_uuid, operation_type, status, detail, checksum)
		VALUES (?, 'afilevault', ?, 'Disk encryption', 'command', ?, ?, ?, UNHEX(MD5('x')))`,
		h.UUID, mobileconfig.FleetFileVaultPayloadIdentifier, operation, status, detail)
}

func (f *openframeWindowsMDMFixture) fileVaultKey(t *testing.T, h *fleet.Host, key string, decryptable *bool) {
	_, err := f.ds.SetOrUpdateHostDiskEncryptionKey(t.Context(), h, key, "", decryptable)
	require.NoError(t, err)
}

func (f *openframeWindowsMDMFixture) recordFileVault(t *testing.T) {
	require.NoError(t, f.ds.OpenframeRecordFileVaultResults(openframeSharedCtx(t.Context())))
}

func TestOpenframeTeamsRequiringFileVault(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	mac, pc := f.mac(t, "mac-a", "uuid-mac-a", f.teamA.ID), f.host(t, "pc-b", "uuid-pc-b", f.teamB.ID)
	teams := func() []*uint {
		ids, err := f.ds.OpenframeTeamsRequiringFileVault(t.Context())
		require.NoError(t, err)
		return ids
	}

	f.requireFileVault(t, f.teamB.ID, true, pc)
	require.Empty(t, teams(), "BitLocker needs no FileVault profile")

	f.requireFileVault(t, f.teamA.ID, true, mac)
	require.Equal(t, []*uint{&f.teamA.ID}, teams())

	f.requireFileVault(t, f.teamA.ID, false, mac)
	require.Empty(t, teams())
}

func TestOpenframeFileVaultReachesOnlyRequiredMacs(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	required, other := f.enrolledMac(t, "mac-a1", f.teamA.ID), f.enrolledMac(t, "mac-a2", f.teamA.ID)
	foreign := f.enrolledMac(t, "mac-b1", f.teamB.ID)
	f.fileVaultProfile(t, f.teamA.ID)
	f.fileVaultProfile(t, f.teamB.ID)
	f.requireFileVault(t, f.teamA.ID, true, required)

	reached := func(ctx context.Context) map[uint]bool {
		hosts, profiles, members, _, err := f.ds.GetAppleProfileReconcileSnapshot(ctx, "", 100)
		require.NoError(t, err)
		require.Len(t, hosts, 3)
		require.Len(t, profiles, 2)
		got := make(map[uint]bool)
		for _, p := range profiles {
			require.Equal(t, fleet.AppleProfileIncludeAny, p.IncludeMode)
			require.Len(t, p.IncludeLabels, 1)
			require.False(t, p.HasBrokenLabel())
			for _, h := range hosts {
				if _, ok := members[h.HostID][*p.IncludeLabels[0].LabelID]; ok && h.EffectiveTeamID() == p.TeamID {
					got[h.HostID] = true
				}
			}
		}
		return got
	}
	ctx := openframeSharedCtx(t.Context())
	require.Equal(t, map[uint]bool{required.ID: true}, reached(ctx))

	profiles, err := f.ds.ListAppleProfilesForReconcileByTeam(ctx, f.teamA.ID)
	require.NoError(t, err)
	require.Len(t, profiles, 1)
	labelID := *profiles[0].IncludeLabels[0].LabelID
	members, err := f.ds.BulkGetHostLabelMemberships(ctx, []uint{required.ID, other.ID, foreign.ID}, []uint{labelID})
	require.NoError(t, err)
	require.Equal(t, map[uint]map[uint]struct{}{required.ID: {labelID: {}}}, members)

	f.requireFileVault(t, f.teamA.ID, false, required)
	require.Empty(t, reached(ctx), "lifting takes the profile away")

	profiles, err = f.ds.ListAppleProfilesForReconcileByTeam(t.Context(), f.teamA.ID)
	require.NoError(t, err)
	require.Empty(t, profiles[0].IncludeLabels, "upstream's profile is the whole team's")
}

func TestOpenframeFileVaultMembersWithOtherLabels(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	mac := f.mac(t, "mac-a", "uuid-mac-a", f.teamA.ID)
	f.requireFileVault(t, f.teamA.ID, true, mac)
	label, err := f.ds.NewLabel(t.Context(), &fleet.Label{Name: "laptops", Query: "SELECT 1"})
	require.NoError(t, err)
	f.exec(t, `INSERT INTO label_membership (host_id, label_id) VALUES (?, ?)`, mac.ID, label.ID)

	members, err := f.ds.BulkGetHostLabelMemberships(t.Context(), []uint{mac.ID}, []uint{openframeFileVaultLabelID, label.ID})
	require.NoError(t, err)
	require.Equal(t, map[uint]map[uint]struct{}{mac.ID: {openframeFileVaultLabelID: {}, label.ID: {}}}, members)
}

func TestOpenframeFileVaultResult(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	mac, other := f.mac(t, "mac-a", "uuid-mac-a", f.teamA.ID), f.mac(t, "mac-b", "uuid-mac-b", f.teamB.ID)
	pc := f.host(t, "pc-a", "uuid-pc-a", f.teamA.ID)
	f.requireFileVault(t, f.teamA.ID, true, mac, pc)
	f.requireFileVault(t, f.teamB.ID, true, other)
	require.NoError(t, f.ds.OpenframeRecordDiskEncryptionResult(t.Context(), pc, "no TPM found", false, fleet.OpenframeDiskEncryptionKeyID{}))
	stored := func(h *fleet.Host) bool { return f.diskEncryptionRow(t, h).KeyStoredAt != nil }
	failure := func(h *fleet.Host) string { return f.diskEncryptionRow(t, h).ClientError }

	f.fileVaultKey(t, mac, "", new(false))
	f.recordFileVault(t)
	require.Empty(t, failure(mac), "a key made before the profile is there would not reach Fleet")

	f.fileVaultStatus(t, mac, fleet.MDMOperationTypeInstall, &fleet.MDMDeliveryFailed, strings.Repeat("x", 300))
	f.recordFileVault(t)
	require.Len(t, failure(mac), 255)
	require.Contains(t, failure(mac), openframeFileVaultProfileFailed+"xx")

	f.fileVaultStatus(t, mac, fleet.MDMOperationTypeInstall, &fleet.MDMDeliveryVerified, "")
	f.recordFileVault(t)
	require.Equal(t, openframeFileVaultKeyMissing, failure(mac))
	require.False(t, stored(mac))

	f.fileVaultKey(t, mac, "encrypted-key", nil)
	f.recordFileVault(t)
	require.Empty(t, failure(mac), "not checked yet")
	require.False(t, stored(mac))

	require.NoError(t, f.ds.SetHostsDiskEncryptionKeyStatus(t.Context(), []uint{mac.ID}, false, time.Now().Add(time.Hour)))
	f.recordFileVault(t)
	require.Equal(t, openframeFileVaultKeyUnreadable, failure(mac))

	require.NoError(t, f.ds.SetHostsDiskEncryptionKeyStatus(t.Context(), []uint{mac.ID}, true, time.Now().Add(time.Hour)))
	require.NoError(t, f.ds.OpenframeRecordFileVaultResults(t.Context()))
	require.False(t, stored(mac), "nothing outside OpenFrame mode")
	f.recordFileVault(t)
	require.Empty(t, failure(mac))
	require.True(t, stored(mac))

	f.exec(t, `UPDATE openframe_host_disk_encryption SET updated_at = '2026-01-01 00:00:00' WHERE host_id = ?`, mac.ID)
	f.recordFileVault(t)
	require.Equal(t, 1, f.count(t, `SELECT COUNT(*) FROM openframe_host_disk_encryption WHERE updated_at = '2026-01-01 00:00:00'`),
		"the same result writes nothing")

	require.NoError(t, f.ds.SetOrUpdateHostDisksEncryption(t.Context(), mac.ID, false, nil))
	f.recordFileVault(t)
	require.False(t, stored(mac), "FileVault was turned off")
	require.Empty(t, failure(mac))
	require.NoError(t, f.ds.SetOrUpdateHostDisksEncryption(t.Context(), mac.ID, true, nil))
	f.recordFileVault(t)
	require.True(t, stored(mac))

	f.requireFileVault(t, f.teamA.ID, false, mac)
	f.fileVaultStatus(t, mac, fleet.MDMOperationTypeRemove, &fleet.MDMDeliveryFailed, "busy")
	f.recordFileVault(t)
	require.True(t, stored(mac), "FileVault stays on, and its key stays")
	require.Empty(t, failure(mac))

	require.False(t, stored(other))
	require.Empty(t, failure(other))
	require.Equal(t, "no TPM found", failure(pc), "a PC's result is what fleetd sent")
}

func TestOpenframeFileVaultKeyFollowsNoHostToAnotherTenant(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	mac := f.mac(t, "mac-a", "uuid-mac-a", f.teamA.ID)
	f.fileVaultProfile(t, f.teamB.ID)
	f.requireFileVault(t, f.teamA.ID, true, mac)
	f.fileVaultKey(t, mac, "encrypted-key", new(true))
	f.recordFileVault(t)
	require.NotNil(t, f.diskEncryptionRow(t, mac).KeyStoredAt)

	require.NoError(t, f.ds.AddHostsToTeam(openframeSharedCtx(t.Context()), fleet.NewAddHostsToTeamParams(&f.teamB.ID, []uint{mac.ID})))
	_, err := f.ds.GetHostDiskEncryptionKey(t.Context(), mac.ID)
	require.True(t, fleet.IsNotFound(err))
	f.recordFileVault(t)
	require.Nil(t, f.diskEncryptionRow(t, mac).KeyStoredAt)
}

func TestOpenframeFileVaultStaysInTheTenant(t *testing.T) {
	f := newOpenframeWindowsMDMFixture(t, CreateMySQLDS(t))
	ctx := openframeSharedCtx(t.Context())
	mac := f.enrolledMac(t, "mac-a", f.teamA.ID)
	f.fileVaultProfile(t, f.teamA.ID)
	f.fileVaultProfile(t, f.teamB.ID)
	failure := func(h *fleet.Host) string { return f.diskEncryptionRow(t, h).ClientError }

	f.requireFileVault(t, f.teamA.ID, true, mac)
	installs, removes := f.reconcileApple(t, ctx)
	require.Equal(t, map[string][]uint{mac.UUID: {f.teamA.ID}}, installs)
	require.Empty(t, removes)
	f.recordFileVault(t)
	require.Empty(t, failure(mac))

	twin := f.mac(t, "mac-a-twin", mac.UUID, f.teamB.ID)
	f.requireFileVault(t, f.teamB.ID, true, twin)
	f.fileVaultStatus(t, mac, fleet.MDMOperationTypeInstall, &fleet.MDMDeliveryVerified, "")
	installs, removes = f.reconcileApple(t, ctx)
	require.Empty(t, installs, "another tenant's profile never reaches the Mac")
	require.Empty(t, removes)
	f.recordFileVault(t)
	require.Equal(t, openframeFileVaultNotOneMac, failure(mac))
	require.Equal(t, openframeFileVaultNotOneMac, failure(twin), "not the status of the other tenant's profile")

	require.NoError(t, f.ds.OpenframeRecordFileVaultResults(fleet.NewOpenframeModeContext(t.Context())))
	require.Empty(t, failure(mac), "only shared mode skips a Mac")

	f.exec(t, `UPDATE hosts SET uuid = 'uuid-other' WHERE id = ?`, twin.ID)
	f.recordFileVault(t)
	require.Empty(t, failure(mac))
	require.Empty(t, failure(twin), "not enrolled in MDM")

	for _, enrolledInto := range []*uint{&f.teamB.ID, nil} {
		f.exec(t, `UPDATE nano_devices SET enroll_team_id = ? WHERE id = ?`, enrolledInto, mac.UUID)
		f.recordFileVault(t)
		require.Equal(t, openframeFileVaultNotOneMac, failure(mac))
		f.exec(t, `UPDATE nano_devices SET enroll_team_id = ? WHERE id = ?`, f.teamA.ID, mac.UUID)
		f.recordFileVault(t)
		require.Empty(t, failure(mac))
	}

	f.requireFileVault(t, f.teamA.ID, false, mac)
	f.exec(t, `UPDATE nano_devices SET enroll_team_id = NULL WHERE id = ?`, mac.UUID)
	f.recordFileVault(t)
	require.Empty(t, failure(mac), "nothing is asked of it any more")
}
