// >>> OPENFRAME(windows-disk-encryption): BitLocker required per host on Fleet Free — openframe/docs/windows-disk-encryption.md

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/contexts/license"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/service/osquery_utils"
)

type openframeHostsDiskEncryptionRequest struct {
	HostIDs []uint `json:"host_ids"`
}

type openframeHostsDiskEncryptionResponse struct {
	Hosts uint  `json:"hosts"`
	Err   error `json:"error,omitempty"`
}

func (r openframeHostsDiskEncryptionResponse) Error() error { return r.Err }

func openframeRequireHostsDiskEncryptionEndpoint(ctx context.Context, request any, svc fleet.Service) (fleet.Errorer, error) {
	return openframeSetHostsDiskEncryption(ctx, request, svc, true), nil
}

func openframeLiftHostsDiskEncryptionEndpoint(ctx context.Context, request any, svc fleet.Service) (fleet.Errorer, error) {
	return openframeSetHostsDiskEncryption(ctx, request, svc, false), nil
}

func openframeSetHostsDiskEncryption(ctx context.Context, request any, svc fleet.Service, required bool) fleet.Errorer {
	req := request.(*openframeHostsDiskEncryptionRequest)
	hosts, err := svc.OpenframeSetHostsDiskEncryption(ctx, req.HostIDs, required)
	return openframeHostsDiskEncryptionResponse{Hosts: hosts, Err: err}
}

func (svc *Service) OpenframeSetHostsDiskEncryption(ctx context.Context, hostIDs []uint, required bool) (uint, error) {
	if err := svc.authorizeOpenframeDiskEncryption(ctx); err != nil {
		return 0, err
	}
	applied, err := svc.ds.OpenframeSetHostsDiskEncryption(ctx, hostIDs, required)
	return applied, ctxerr.Wrap(ctx, err, "set the hosts required to encrypt")
}

type openframeReplaceHostsDiskEncryptionRequest struct {
	HostIDs    []uint `json:"host_ids"`
	Generation int64  `json:"generation"`
	MaxLift    *uint  `json:"max_lift"`
}

type openframeReplaceHostsDiskEncryptionResponse struct {
	fleet.OpenframeDiskEncryptionReplaced
	Err error `json:"error,omitempty"`
}

func (r openframeReplaceHostsDiskEncryptionResponse) Error() error { return r.Err }

func openframeReplaceHostsDiskEncryptionEndpoint(ctx context.Context, request any, svc fleet.Service) (fleet.Errorer, error) {
	req := request.(*openframeReplaceHostsDiskEncryptionRequest)
	replaced, err := svc.OpenframeReplaceHostsDiskEncryption(ctx, req.HostIDs, req.Generation, req.MaxLift)
	return openframeReplaceHostsDiskEncryptionResponse{OpenframeDiskEncryptionReplaced: replaced, Err: err}, nil
}

// OpenframeReplaceHostsDiskEncryption makes hostIDs the full set of the tenant's hosts required to encrypt. A
// missing host_ids is refused, so that a request without them never lifts every host; an empty list lifts them all.
func (svc *Service) OpenframeReplaceHostsDiskEncryption(ctx context.Context, hostIDs []uint, generation int64, maxLift *uint) (fleet.OpenframeDiskEncryptionReplaced, error) {
	if err := svc.authorizeOpenframeDiskEncryption(ctx); err != nil {
		return fleet.OpenframeDiskEncryptionReplaced{}, err
	}
	invalid := &fleet.InvalidArgumentError{}
	if hostIDs == nil {
		invalid.Append("host_ids", "is required; an empty list lifts every host")
	}
	if generation < 0 {
		invalid.Append("generation", "must be nonnegative")
	}
	if invalid.HasErrors() {
		return fleet.OpenframeDiskEncryptionReplaced{}, ctxerr.Wrap(ctx, invalid)
	}
	replaced, err := svc.ds.OpenframeReplaceHostsDiskEncryption(ctx, hostIDs, generation, maxLift)
	return replaced, ctxerr.Wrap(ctx, err, "replace the hosts required to encrypt")
}

func (svc *Service) authorizeOpenframeDiskEncryption(ctx context.Context) error {
	payload := fleet.MDMAppleSettingsPayload{}
	if teamID, ok := fleet.OpenframeTeamID(ctx); ok {
		payload.TeamID = &teamID
	}
	if err := svc.authz.Authorize(ctx, payload, fleet.ActionWrite); err != nil {
		return ctxerr.Wrap(ctx, err)
	}
	if !fleet.OpenframeWindowsDiskEncryptionEnabled(ctx) {
		return &fleet.BadRequestError{Message: "openframe mode is not enabled"}
	}
	return nil
}

// openframeDiskEncryptionConfigured replaces the team's setting with the host's own requirement for a Windows or Mac
// host in OpenFrame mode. Read only for a host that could be told to encrypt.
func (svc *Service) openframeDiskEncryptionConfigured(ctx context.Context, host *fleet.Host, teamConfigured, connected bool) (bool, error) {
	platform := host.FleetPlatform()
	if !fleet.OpenframeWindowsDiskEncryptionEnabled(ctx) || (platform != "windows" && platform != "darwin") {
		return teamConfigured, nil
	}
	if !connected {
		return false, nil
	}
	asked, err := svc.ds.OpenframeHostDiskEncryption(ctx, host)
	if err != nil {
		return false, ctxerr.Wrap(ctx, err, "read the host's disk encryption requirement")
	}
	return asked.Required || (platform == "windows" && asked.KeyReplaced), nil
}

// openframeAcceptsDiskEncryptionKey reports whether the host's key is stored. In OpenFrame mode the key of a Windows
// host that was ever required to encrypt is: fleetd may have removed the host's other recovery keys before sending it.
func (svc *Service) openframeAcceptsDiskEncryptionKey(ctx context.Context, host *fleet.Host) (bool, error) {
	if !fleet.OpenframeWindowsDiskEncryptionEnabled(ctx) || host.FleetPlatform() != "windows" {
		return osquery_utils.IsDiskEncryptionEnabledForHost(ctx, svc.logger, svc.ds, host), nil
	}
	asked, err := svc.ds.OpenframeHostDiskEncryption(ctx, host)
	if err != nil {
		return false, ctxerr.Wrap(ctx, err, "read the host's disk encryption requirement")
	}
	return asked.EverRequired, nil
}

// openframeAcceptsKeyOutsideMDM reports whether a key is stored for a host that is not in MDM: it may have left MDM while
// fleetd was sending the key, and fleetd sends it again only while it is told to encrypt. Errors are not taken.
func (svc *Service) openframeAcceptsKeyOutsideMDM(ctx context.Context, host *fleet.Host, encryptionKey, clientError string) (bool, error) {
	if encryptionKey == "" || clientError != "" ||
		!fleet.OpenframeWindowsDiskEncryptionEnabled(ctx) || host.FleetPlatform() != "windows" {
		return false, nil
	}
	return svc.openframeAcceptsDiskEncryptionKey(ctx, host)
}

// SetOrUpdateDiskEncryptionKey stores the key fleetd sent, as upstream.
func (svc *Service) SetOrUpdateDiskEncryptionKey(ctx context.Context, encryptionKey, clientError string) error {
	return svc.setOrUpdateDiskEncryptionKey(ctx, encryptionKey, clientError, "")
}

// OpenframeSetOrUpdateDiskEncryptionKey stores the key fleetd sent with its BitLocker Key ID. An ID that is not a key
// protector ID is dropped, never the key: the key is what opens the drive.
func (svc *Service) OpenframeSetOrUpdateDiskEncryptionKey(ctx context.Context, encryptionKey, clientError, keyProtectorID string) error {
	return svc.setOrUpdateDiskEncryptionKey(ctx, encryptionKey, clientError, keyProtectorID)
}

// openframeRecordDiskEncryptionResult records fleetd's result for a Windows host in OpenFrame mode. encryptedKey is the
// key as stored, empty when none was; the Key ID is kept with the SHA-256 of it.
func (svc *Service) openframeRecordDiskEncryptionResult(ctx context.Context, host *fleet.Host, clientError, encryptedKey, keyProtectorID string) error {
	if !fleet.OpenframeWindowsDiskEncryptionEnabled(ctx) || host.FleetPlatform() != "windows" {
		return nil
	}
	keyStored := encryptedKey != ""
	var keyID fleet.OpenframeDiskEncryptionKeyID
	if keyStored {
		keyID = fleet.OpenframeDiskEncryptionKeyID{
			ProtectorID:        fleet.OpenframeKeyProtectorID(keyProtectorID),
			EncryptedKeySHA256: openframeSHA256(encryptedKey),
		}
		if keyID.ProtectorID == "" && keyProtectorID != "" {
			svc.logger.WarnContext(ctx, "dropping a BitLocker Key ID that is not a key protector ID", "host_id", host.ID)
		}
	}
	return svc.ds.OpenframeRecordDiskEncryptionResult(ctx, host, clientError, keyStored, keyID)
}

// openframeAddKeyProtectorID adds to a Windows host's current key the BitLocker Key ID fleetd sent with it. The key is
// read out without the ID when the ID can't be read: it is what opens the drive.
func (svc *Service) openframeAddKeyProtectorID(ctx context.Context, host *fleet.Host, key *fleet.HostDiskEncryptionKey) {
	if !fleet.OpenframeWindowsDiskEncryptionEnabled(ctx) || host.FleetPlatform() != "windows" {
		return
	}
	id, err := svc.ds.OpenframeDiskEncryptionKeyProtectorID(ctx, host, openframeSHA256(key.Base64Encrypted))
	if err != nil {
		svc.logger.WarnContext(ctx, "the BitLocker Key ID of the host's key can't be read, returning the key without it",
			"host_id", host.ID, "err", err)
		return
	}
	key.KeyProtectorID = id
}

func openframeSHA256(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func openframeShowsBitLockerStatus(ctx context.Context) bool {
	return license.IsPremium(ctx) || fleet.OpenframeWindowsDiskEncryptionEnabled(ctx)
}

// <<< OPENFRAME(windows-disk-encryption)
