// OPENFRAME(macos-enrollment)
package service

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/fleetdm/fleet/v4/server/config"
	"github.com/fleetdm/fleet/v4/server/fleet"
	apple_mdm "github.com/fleetdm/fleet/v4/server/mdm/apple"
	"github.com/fleetdm/fleet/v4/server/mdm/nanodep/tokenpki"
	"github.com/fleetdm/fleet/v4/server/mdm/nanomdm/mdm"
	"github.com/fleetdm/fleet/v4/server/mock"
	mdmmock "github.com/fleetdm/fleet/v4/server/mock/mdm"
	"github.com/jmoiron/sqlx"
	"github.com/smallstep/pkcs7"
	"github.com/stretchr/testify/require"
)

const openframeTestInstanceURL = "https://instance.example.com"

type openframeMacOSEnrollmentFixture struct {
	ctx       context.Context
	ds        *mock.Store
	cfg       *config.FleetConfig
	storage   *mdmmock.MDMAppleStore
	commander *apple_mdm.MDMAppleCommander
	addresses map[uint]string
}

func newOpenframeMacOSEnrollmentFixture(t *testing.T) *openframeMacOSEnrollmentFixture {
	ctx, _, ds, cfg, storage, commander := setupTest(t)
	f := &openframeMacOSEnrollmentFixture{
		ctx: context.WithValue(ctx, openframeSharedModeCtxKey{}, true), ds: ds, cfg: cfg, storage: storage, commander: commander,
		addresses: map[uint]string{1: "https://a.example.com/mdm", 2: "https://b.example.com/mdm/", 3: ""},
	}
	ds.AppConfigFunc = func(ctx context.Context) (*fleet.AppConfig, error) {
		appConfig := &fleet.AppConfig{OrgInfo: fleet.OrgInfo{OrgName: "Org"}}
		appConfig.ServerSettings.ServerURL = openframeTestInstanceURL
		appConfig.MDM.EnabledAndConfigured = true
		if teamID, pinned := fleet.OpenframeTeamID(ctx); pinned {
			appConfig.MDM.WindowsServerURL = f.addresses[teamID]
		}
		return appConfig, nil
	}
	ds.VerifyEnrollSecretFunc = func(_ context.Context, secret string) (*fleet.EnrollSecret, error) {
		teamID, ok := map[string]uint{"secret-a": 1, "secret-b": 2, "secret-no-address": 3}[secret]
		if secret == "secret-no-team" {
			return &fleet.EnrollSecret{Secret: secret}, nil
		}
		if !ok {
			return nil, newNotFoundError()
		}
		return &fleet.EnrollSecret{Secret: secret, TeamID: &teamID}, nil
	}
	ds.TeamIDsWithSetupExperienceIdPEnabledFunc = func(context.Context) ([]uint, error) { return nil, nil }
	ds.TeamLiteFunc = func(_ context.Context, id uint) (*fleet.TeamLite, error) { return &fleet.TeamLite{ID: id}, nil }
	return f
}

func (f *openframeMacOSEnrollmentFixture) service(t *testing.T) fleet.Service {
	svc, _ := newTestServiceWithConfig(t, f.ds, config.TestConfig(), nil, nil)
	return svc
}

func (f *openframeMacOSEnrollmentFixture) acceptPushes() {
	f.storage.RetrievePushInfoFunc = func(_ context.Context, ids []string) (map[string]*mdm.Push, error) {
		pushes := make(map[string]*mdm.Push, len(ids))
		for _, id := range ids {
			pushes[id] = &mdm.Push{Token: []byte(id)}
		}
		return pushes, nil
	}
	f.storage.RetrievePushCertFunc = func(context.Context, string) (*tls.Certificate, string, error) {
		cert, err := tls.LoadX509KeyPair("testdata/server.pem", "testdata/server.key")
		return &cert, "", err
	}
	f.storage.IsPushCertStaleFunc = func(context.Context, string, string) (bool, error) { return false, nil }
}

func openframeSignedContent(t *testing.T, signed []byte) string {
	parsed, err := pkcs7.Parse(signed)
	require.NoError(t, err)
	return string(parsed.Content)
}

func TestOpenframeOTAProfileOnTenantAddress(t *testing.T) {
	f := newOpenframeMacOSEnrollmentFixture(t)
	svc := f.service(t)
	for secret, want := range map[string]string{
		"secret-a": "https://a.example.com/mdm/api/v1/fleet/ota_enrollment?enroll_secret=secret-a",
		"secret-b": "https://b.example.com/mdm/api/v1/fleet/ota_enrollment?enroll_secret=secret-b",
	} {
		profile, err := svc.GetOTAProfile(f.ctx, secret, "")
		require.NoError(t, err)
		content := openframeSignedContent(t, profile)
		require.Contains(t, content, want)
		require.NotContains(t, content, openframeTestInstanceURL)
	}

	_, err := svc.GetOTAProfile(f.ctx, "unknown", "")
	var forbidden *fleet.OTAForbiddenError
	require.ErrorAs(t, err, &forbidden)

	_, err = svc.GetOTAProfile(f.ctx, "secret-no-address", "")
	var badRequest *fleet.BadRequestError
	require.ErrorAs(t, err, &badRequest)
	require.Equal(t, openframeNoMDMAddressMessage, badRequest.Message)

	_, err = svc.GetOTAProfile(f.ctx, "secret-no-team", "")
	require.ErrorContains(t, err, "no tenant")

	profile, err := svc.GetOTAProfile(t.Context(), "secret-a", "")
	require.NoError(t, err)
	require.Contains(t, openframeSignedContent(t, profile), openframeTestInstanceURL+"/api/v1/fleet/ota_enrollment", "outside shared mode")
}

func TestOpenframeEnrollmentProfileOnTenantAddress(t *testing.T) {
	f := newOpenframeMacOSEnrollmentFixture(t)
	svc := f.service(t)
	signer, key, err := apple_mdm.NewSCEPCACertKey()
	require.NoError(t, err)
	assets, err := f.ds.GetAllMDMConfigAssetsByName(f.ctx, nil, nil)
	require.NoError(t, err)
	assets[fleet.MDMAssetCACert] = fleet.MDMConfigAsset{Value: tokenpki.PEMCertificate(signer.Raw)}
	assets[fleet.MDMAssetCAKey] = fleet.MDMConfigAsset{Value: tokenpki.PEMRSAPrivateKey(key)}
	f.ds.GetAllMDMConfigAssetsByNameFunc = func(context.Context, []fleet.MDMAssetName, sqlx.QueryerContext) (map[fleet.MDMAssetName]fleet.MDMConfigAsset, error) {
		return assets, nil
	}
	var ingested []uint
	f.ds.IngestMDMAppleDeviceFromOTAEnrollmentFunc = func(_ context.Context, teamID *uint, _ string, _ fleet.MDMAppleMachineInfo) error {
		ingested = append(ingested, *teamID)
		return nil
	}
	enroll := func(ctx context.Context, secret string) (string, error) {
		profile, err := svc.MDMAppleProcessOTAEnrollment(ctx, []*x509.Certificate{signer}, signer, secret, "", fleet.MDMAppleMachineInfo{Serial: "s"})
		if err != nil {
			return "", err
		}
		return openframeSignedContent(t, profile), nil
	}

	content, err := enroll(f.ctx, "secret-b")
	require.NoError(t, err)
	require.Contains(t, content, "https://b.example.com/mdm/apple/mdm")
	require.Contains(t, content, "https://b.example.com/mdm/apple/scep")
	require.NotContains(t, content, "/mdm/mdm/")
	require.NotContains(t, content, openframeTestInstanceURL)
	require.Equal(t, []uint{2}, ingested)

	_, err = enroll(f.ctx, "secret-no-address")
	require.ErrorContains(t, err, "no public MDM address")
	require.Equal(t, []uint{2}, ingested, "a refused device gets no host")

	content, err = enroll(t.Context(), "secret-b")
	require.NoError(t, err)
	require.Contains(t, content, openframeTestInstanceURL+"/mdm/apple/mdm", "outside shared mode")
}

func TestOpenframeEnrollPagePrefix(t *testing.T) {
	f := newOpenframeMacOSEnrollmentFixture(t)
	for secret, want := range map[string]string{
		"secret-a": "/mdm", "secret-b": "/mdm", "secret-no-address": "/upstream", "unknown": "/upstream", "": "/upstream",
	} {
		prefix, err := openframeEnrollPagePrefix(f.ctx, f.ds, secret, "/upstream")
		require.NoError(t, err)
		require.Equal(t, want, prefix, secret)
	}
	prefix, err := openframeEnrollPagePrefix(t.Context(), f.ds, "secret-a", "/upstream")
	require.NoError(t, err)
	require.Equal(t, "/upstream", prefix, "outside shared mode")

	enrollURL, err := generateEnrollOTAURL("/mdm", "secret-a")
	require.NoError(t, err)
	require.Equal(t, "/mdm/api/v1/fleet/enrollment_profiles/ota?enroll_secret=secret-a", enrollURL)

	f.ds.VerifyEnrollSecretFunc = func(context.Context, string) (*fleet.EnrollSecret, error) { return nil, errors.New("db down") }
	_, err = openframeEnrollPagePrefix(f.ctx, f.ds, "secret-a", "")
	require.ErrorContains(t, err, "db down")
}

func TestOpenframeRenewSCEPPerTenant(t *testing.T) {
	f := newOpenframeMacOSEnrollmentFixture(t)
	f.ds.GetHostCertAssociationsToExpireFunc = func(context.Context, int, int) ([]fleet.SCEPIdentityAssociation, error) {
		return []fleet.SCEPIdentityAssociation{
			{HostUUID: "a1"}, {HostUUID: "no-address"}, {HostUUID: "b1"}, {HostUUID: "a2"}, {HostUUID: "no-tenant"},
			{HostUUID: "with-reference", EnrollReference: "reference"},
		}, nil
	}
	f.ds.OpenframeAppleEnrollmentTeamsFunc = func(_ context.Context, uuids []string) (map[string]uint, error) {
		require.ElementsMatch(t, []string{"a1", "a2", "b1", "no-address", "no-tenant"}, uuids)
		return map[string]uint{"a1": 1, "a2": 1, "b1": 2, "no-address": 3}, nil
	}
	sent, renewed := map[string][]string{}, map[string][]string{}
	f.storage.EnqueueCommandFunc = func(_ context.Context, ids []string, cmd *mdm.CommandWithSubtype) (map[string]error, error) {
		require.Equal(t, "InstallProfile", cmd.Command.Command.RequestType)
		sent[cmd.CommandUUID] = ids
		return map[string]error{}, nil
	}
	f.acceptPushes()
	f.ds.SetCommandForPendingSCEPRenewalFunc = func(_ context.Context, assocs []fleet.SCEPIdentityAssociation, cmdUUID string) error {
		for _, assoc := range assocs {
			renewed[cmdUUID] = append(renewed[cmdUUID], assoc.HostUUID)
		}
		return nil
	}

	var logs strings.Builder
	require.NoError(t, RenewSCEPCertificates(f.ctx, slog.New(slog.NewTextHandler(&logs, nil)), f.ds, f.cfg, f.commander, nil))
	require.Contains(t, logs.String(), "team_id=3")
	require.NotContains(t, logs.String(), "team_id=1")
	require.Contains(t, logs.String(), "host_uuid=no-tenant")
	require.Equal(t, sent, renewed)
	var groups []string
	for _, ids := range sent {
		groups = append(groups, strings.Join(ids, ","))
	}
	require.ElementsMatch(t, []string{"a1,a2", "b1", "with-reference"}, groups)
}

func TestOpenframeRenewSCEPWithoutTenantsRenewsTheOthers(t *testing.T) {
	f := newOpenframeMacOSEnrollmentFixture(t)
	f.ds.GetHostCertAssociationsToExpireFunc = func(context.Context, int, int) ([]fleet.SCEPIdentityAssociation, error) {
		return []fleet.SCEPIdentityAssociation{{HostUUID: "a1"}, {HostUUID: "with-reference", EnrollReference: "reference"}}, nil
	}
	f.ds.OpenframeAppleEnrollmentTeamsFunc = func(context.Context, []string) (map[string]uint, error) {
		return nil, errors.New("db down")
	}
	var renewed []string
	f.storage.EnqueueCommandFunc = func(context.Context, []string, *mdm.CommandWithSubtype) (map[string]error, error) {
		return map[string]error{}, nil
	}
	f.acceptPushes()
	f.ds.SetCommandForPendingSCEPRenewalFunc = func(_ context.Context, assocs []fleet.SCEPIdentityAssociation, _ string) error {
		for _, assoc := range assocs {
			renewed = append(renewed, assoc.HostUUID)
		}
		return nil
	}

	var logs strings.Builder
	require.NoError(t, RenewSCEPCertificates(f.ctx, slog.New(slog.NewTextHandler(&logs, nil)), f.ds, f.cfg, f.commander, nil))
	require.Contains(t, logs.String(), "db down")
	require.Equal(t, []string{"with-reference"}, renewed)
}

func TestOpenframeAppleProtocolServerURL(t *testing.T) {
	f := newOpenframeMacOSEnrollmentFixture(t)
	f.addresses[4] = "https://root.example.com"
	for teamID, want := range map[uint]string{1: "https://a.example.com", 2: "https://b.example.com", 4: "https://root.example.com"} {
		serverURL, err := openframeAppleProtocolServerURL(f.ctx, f.ds, &teamID, openframeTestInstanceURL)
		require.NoError(t, err)
		require.Equal(t, want, serverURL)
	}
	for _, teamID := range []*uint{nil, new(uint(0))} {
		_, err := openframeAppleProtocolServerURL(f.ctx, f.ds, teamID, openframeTestInstanceURL)
		require.ErrorContains(t, err, "no tenant")
	}
}

func TestOpenframeMacOSMDMCheckInRecorded(t *testing.T) {
	var recorded []string
	recordErr := errors.New("db down")
	ds := new(mock.Store)
	ds.OpenframeRecordMacOSMDMCheckInFunc = func(_ context.Context, hostUUID string) error {
		recorded = append(recorded, hostUUID)
		return recordErr
	}
	ds.GetMDMAppleEnrolledDeviceDeletedFromFleetFunc = func(context.Context, string) (*fleet.MDMAppleEnrolledDeviceInfo, error) {
		return nil, newNotFoundError()
	}
	ds.CleanAppleMDMLockFunc = func(context.Context, string) error { return nil }
	svc := &MDMAppleCheckinAndCommandService{ds: ds, logger: slog.New(slog.DiscardHandler)}
	checkIn := func(shared bool, id string, kind mdm.EnrollType) {
		ctx := context.WithValue(t.Context(), openframeSharedModeCtxKey{}, shared)
		_, err := svc.CommandAndReportResults(&mdm.Request{Context: ctx, EnrollID: &mdm.EnrollID{ID: id, Type: kind}}, &mdm.CommandResults{Status: "Idle"})
		require.NoError(t, err)
	}
	checkIn(true, "uuid-1", mdm.Device)
	checkIn(true, "uuid-1:user", mdm.User)
	checkIn(false, "uuid-1", mdm.Device)
	require.Equal(t, []string{"uuid-1"}, recorded)
}
