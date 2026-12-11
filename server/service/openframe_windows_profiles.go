// >>> OPENFRAME(windows-profile-hosts): tenant-facing direct assignments for Windows profiles.
package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/fleetdm/fleet/v4/server/authz"
	"github.com/fleetdm/fleet/v4/server/contexts/ctxdb"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mdm/microsoft/syncml"
	"github.com/fleetdm/fleet/v4/server/platform/endpointer"
	"github.com/fleetdm/fleet/v4/server/variables"
	"github.com/google/uuid"
)

type openframeCreateWindowsProfileRequest struct {
	ProfileUUID string `json:"profile_uuid"`
	Name        string `json:"name"`
	SyncML      string `json:"syncml"`
	HostIDs     []uint `json:"host_ids"`
}

type openframeWindowsProfileResponse struct {
	ProfileUUID string `json:"profile_uuid"`
	Name        string `json:"name"`
	SyncML      string `json:"syncml,omitempty"`
	Err         error  `json:"error,omitempty"`
}

func (r openframeWindowsProfileResponse) Error() error { return r.Err }

func openframeCreateWindowsProfileEndpoint(ctx context.Context, request interface{}, svc fleet.Service) (fleet.Errorer, error) {
	req := request.(*openframeCreateWindowsProfileRequest)
	profile, err := svc.OpenframeCreateWindowsProfile(ctx, fleet.MDMWindowsConfigProfile{
		ProfileUUID: req.ProfileUUID,
		Name:        req.Name,
		SyncML:      []byte(req.SyncML),
	}, req.HostIDs)
	if err != nil {
		return openframeWindowsProfileResponse{Err: err}, nil
	}
	return openframeWindowsProfileResponse{ProfileUUID: profile.ProfileUUID, Name: profile.Name}, nil
}

type openframeListWindowsProfilesRequest struct{}

type openframeListWindowsProfilesResponse struct {
	Profiles []openframeWindowsProfileResponse `json:"profiles"`
	Err      error                             `json:"error,omitempty"`
}

func (r openframeListWindowsProfilesResponse) Error() error { return r.Err }

func openframeListWindowsProfilesEndpoint(ctx context.Context, _ interface{}, svc fleet.Service) (fleet.Errorer, error) {
	profiles, err := svc.OpenframeListWindowsProfiles(ctx)
	if err != nil {
		return openframeListWindowsProfilesResponse{Err: err}, nil
	}
	response := openframeListWindowsProfilesResponse{Profiles: make([]openframeWindowsProfileResponse, 0, len(profiles))}
	for _, profile := range profiles {
		response.Profiles = append(response.Profiles, openframeWindowsProfileResponse{ProfileUUID: profile.ProfileUUID, Name: profile.Name})
	}
	return response, nil
}

type openframeWindowsProfileRequest struct {
	ProfileUUID string `url:"profile_uuid"`
}

func openframeGetWindowsProfileEndpoint(ctx context.Context, request interface{}, svc fleet.Service) (fleet.Errorer, error) {
	req := request.(*openframeWindowsProfileRequest)
	profile, err := svc.OpenframeGetWindowsProfile(ctx, req.ProfileUUID)
	if err != nil {
		return openframeWindowsProfileResponse{Err: err}, nil
	}
	return openframeWindowsProfileResponse{ProfileUUID: profile.ProfileUUID, Name: profile.Name, SyncML: string(profile.SyncML)}, nil
}

type openframeWindowsProfileNoContent struct {
	Err error `json:"error,omitempty"`
}

func (r openframeWindowsProfileNoContent) Error() error { return r.Err }
func (r openframeWindowsProfileNoContent) Status() int  { return http.StatusNoContent }

func openframeDeleteWindowsProfileEndpoint(ctx context.Context, request interface{}, svc fleet.Service) (fleet.Errorer, error) {
	req := request.(*openframeWindowsProfileRequest)
	return openframeWindowsProfileNoContent{Err: svc.OpenframeDeleteWindowsProfile(ctx, req.ProfileUUID)}, nil
}

type openframeReplaceWindowsProfileHostsRequest struct {
	ProfileUUID          string `url:"profile_uuid"`
	HostIDs              []uint `json:"host_ids"`
	AssignmentGeneration int64  `json:"assignment_generation"`
}

func openframeReplaceWindowsProfileHostsEndpoint(ctx context.Context, request interface{}, svc fleet.Service) (fleet.Errorer, error) {
	req := request.(*openframeReplaceWindowsProfileHostsRequest)
	return openframeWindowsProfileNoContent{Err: svc.OpenframeReplaceWindowsProfileHosts(ctx, req.ProfileUUID, req.HostIDs, req.AssignmentGeneration)}, nil
}

type openframeResendWindowsProfileRequest struct {
	ProfileUUID string `url:"profile_uuid"`
	HostID      uint   `url:"host_id"`
}

func openframeResendWindowsProfileEndpoint(ctx context.Context, request interface{}, svc fleet.Service) (fleet.Errorer, error) {
	req := request.(*openframeResendWindowsProfileRequest)
	return openframeWindowsProfileNoContent{Err: svc.OpenframeResendWindowsProfile(ctx, req.ProfileUUID, req.HostID)}, nil
}

type openframeWindowsProfileStatusResponse struct {
	Hosts []fleet.OpenframeWindowsProfileHostStatus `json:"hosts"`
	Err   error                                     `json:"error,omitempty"`
}

func (r openframeWindowsProfileStatusResponse) Error() error { return r.Err }

func openframeWindowsProfileStatusEndpoint(ctx context.Context, request interface{}, svc fleet.Service) (fleet.Errorer, error) {
	req := request.(*openframeWindowsProfileRequest)
	hosts, err := svc.OpenframeListWindowsProfileStatus(ctx, req.ProfileUUID)
	return openframeWindowsProfileStatusResponse{Hosts: hosts, Err: err}, nil
}

type openframeEnrolledWindowsProfileHostCountRequest struct {
	HostIDs        []uint `json:"host_ids"`
	IncludeHostIDs bool   `json:"include_host_ids"`
}

type openframeEnrolledWindowsProfileHostCountResponse struct {
	Count   uint    `json:"count"`
	HostIDs *[]uint `json:"host_ids,omitempty"`
	Err     error   `json:"error,omitempty"`
}

func (r openframeEnrolledWindowsProfileHostCountResponse) Error() error { return r.Err }

func openframeCountEnrolledWindowsProfileHostsEndpoint(ctx context.Context, request interface{}, svc fleet.Service) (fleet.Errorer, error) {
	req := request.(*openframeEnrolledWindowsProfileHostCountRequest)
	enrollment, err := svc.OpenframeCountEnrolledWindowsProfileHosts(ctx, req.HostIDs, req.IncludeHostIDs)
	response := openframeEnrolledWindowsProfileHostCountResponse{Count: enrollment.Count, Err: err}
	if req.IncludeHostIDs && err == nil {
		response.HostIDs = &enrollment.HostIDs
	}
	return response, nil
}

func (svc *Service) authorizeOpenframeWindowsProfile(ctx context.Context, action string) (uint, error) {
	team, ok := fleet.OpenframeTeamID(ctx)
	if !ok || team == 0 {
		setAuthCheckedOnPreAuthErr(ctx)
		return 0, fleet.NewAuthRequiredError("missing tenant")
	}
	if err := svc.authz.Authorize(ctx, &fleet.MDMConfigProfileAuthz{TeamID: &team}, action); err != nil {
		return 0, err
	}
	return team, nil
}

func (svc *Service) OpenframeCreateWindowsProfile(ctx context.Context, profile fleet.MDMWindowsConfigProfile, hostIDs []uint) (*fleet.MDMWindowsConfigProfile, error) {
	team, err := svc.authorizeOpenframeWindowsProfile(ctx, fleet.ActionWrite)
	if err != nil {
		return nil, err
	}
	if err := svc.VerifyMDMWindowsConfigured(ctx); err != nil {
		return nil, fleet.NewInvalidArgumentError("profile", fleet.WindowsMDMNotConfiguredMessage)
	}
	if profile.ProfileUUID != "" {
		profile.ProfileUUID, err = parseOpenframeWindowsProfileUUID(profile.ProfileUUID)
		if err != nil {
			return nil, err
		}
	}
	if err := validateOpenframeWindowsProfile(profile); err != nil {
		return nil, err
	}
	teamLite, err := svc.ds.TeamLite(ctx, team)
	if err != nil {
		return nil, err
	}

	result, err := svc.ds.OpenframeCreateWindowsProfile(ctx, profile, hostIDs)
	if err != nil {
		var exists endpointer.ExistsErrorInterface
		if errors.As(err, &exists) {
			return nil, fleet.NewInvalidArgumentError("profile", SameProfileNameUploadErrorMsg).WithStatus(http.StatusConflict)
		}
		return nil, err
	}
	if err := svc.NewActivity(ctx, authz.UserFromContext(ctx), &fleet.ActivityTypeCreatedWindowsProfile{
		TeamID: &team, TeamName: &teamLite.Name, ProfileName: result.Name,
	}); err != nil {
		return nil, err
	}
	return result, nil
}

func parseOpenframeWindowsProfileUUID(profileUUID string) (string, error) {
	const canonicalUUIDLength = 36
	raw := strings.TrimPrefix(profileUUID, fleet.MDMWindowsProfileUUIDPrefix)
	parsed, err := uuid.Parse(raw)
	if err != nil || len(raw) != canonicalUUIDLength || parsed == uuid.Nil {
		return "", fleet.NewInvalidArgumentError("profile_uuid", "must be a Windows profile UUID")
	}
	return fleet.MDMWindowsProfileUUIDPrefix + parsed.String(), nil
}

func validateOpenframeWindowsProfile(profile fleet.MDMWindowsConfigProfile) error {
	const maxNameLength = 255
	if strings.TrimSpace(profile.Name) == "" || utf8.RuneCountInString(profile.Name) > maxNameLength {
		return fleet.NewInvalidArgumentError("name", fmt.Sprintf("must contain between 1 and %d characters", maxNameLength))
	}
	if int64(len(profile.SyncML)) > fleet.MaxProfileSize {
		return fleet.NewInvalidArgumentError("syncml", "profile exceeds the maximum size")
	}
	if variables.ContainsBytes(profile.SyncML) || bytes.Contains(profile.SyncML, []byte(fleet.ServerSecretPrefix)) {
		return fleet.ErrMissingLicense
	}
	if err := profile.ValidateUserProvided(); err != nil {
		return fleet.NewInvalidArgumentError("syncml", err.Error())
	}
	return validateOpenframeWindowsProfileCommands(profile.SyncML)
}

func validateOpenframeWindowsProfileCommands(raw []byte) error {
	commands, err := fleet.UnmarshallMultiTopLevelXMLProfile(raw)
	if err != nil {
		return fleet.NewInvalidArgumentError("syncml", "must be valid XML")
	}
	if len(commands) == 1 && commands[0].XMLName.Local == fleet.CmdAtomic {
		wrapper := commands[0]
		if len(wrapper.Items) > 0 || len(wrapper.ExecCommands) > 0 || len(wrapper.DeleteCommands) > 0 {
			return fleet.NewInvalidArgumentError("syncml", "only Add and Replace commands are supported within Atomic")
		}
		commands = append(wrapper.AddCommands, wrapper.ReplaceCommands...)
	}
	if len(commands) == 0 {
		return fleet.NewInvalidArgumentError("syncml", "at least one Add or Replace command is required")
	}
	for _, command := range commands {
		if err := validateOpenframeWindowsProfileItems(command); err != nil {
			return err
		}
	}
	return nil
}

func validateOpenframeWindowsProfileItems(command fleet.SyncMLCmd) error {
	if command.XMLName.Local != fleet.CmdAdd && command.XMLName.Local != fleet.CmdReplace {
		return fleet.NewInvalidArgumentError("syncml", "only Add and Replace commands are supported")
	}
	if len(command.Items) == 0 {
		return fleet.NewInvalidArgumentError("syncml", "each command must contain at least one Item")
	}
	for _, item := range command.Items {
		if item.Target == nil || strings.TrimSpace(*item.Target) == "" || item.Data == nil {
			return fleet.NewInvalidArgumentError("syncml", "each Item must contain Target/LocURI and Data")
		}
		locURI := strings.ToLower(*item.Target)
		if strings.Contains(locURI, strings.ToLower(syncml.FleetBitLockerTargetLocURI)) {
			return fleet.NewInvalidArgumentError("syncml", syncml.DiskEncryptionProfileRestrictionErrMsg)
		}
		if strings.Contains(locURI, strings.ToLower(syncml.FleetOSUpdateTargetLocURI)) {
			return fleet.ErrMissingLicense
		}
	}
	return nil
}

func (svc *Service) OpenframeListWindowsProfiles(ctx context.Context) ([]fleet.MDMWindowsConfigProfile, error) {
	if _, err := svc.authorizeOpenframeWindowsProfile(ctx, fleet.ActionRead); err != nil {
		return nil, err
	}
	return svc.ds.OpenframeListWindowsProfiles(ctx)
}

func (svc *Service) OpenframeGetWindowsProfile(ctx context.Context, profileUUID string) (*fleet.MDMWindowsConfigProfile, error) {
	if _, err := svc.authorizeOpenframeWindowsProfile(ctx, fleet.ActionRead); err != nil {
		return nil, err
	}
	profileUUID, err := parseOpenframeWindowsProfileUUID(profileUUID)
	if err != nil {
		return nil, err
	}
	return svc.ds.GetMDMWindowsConfigProfile(ctxdb.RequirePrimary(ctx, true), profileUUID)
}

func (svc *Service) OpenframeDeleteWindowsProfile(ctx context.Context, profileUUID string) error {
	if _, err := svc.authorizeOpenframeWindowsProfile(ctx, fleet.ActionWrite); err != nil {
		return err
	}
	profileUUID, err := parseOpenframeWindowsProfileUUID(profileUUID)
	if err != nil {
		return err
	}
	return svc.DeleteMDMWindowsConfigProfile(ctxdb.RequirePrimary(ctx, true), profileUUID)
}

func (svc *Service) OpenframeReplaceWindowsProfileHosts(ctx context.Context, profileUUID string, hostIDs []uint, assignmentGeneration int64) error {
	if _, err := svc.authorizeOpenframeWindowsProfile(ctx, fleet.ActionWrite); err != nil {
		return err
	}
	profileUUID, err := parseOpenframeWindowsProfileUUID(profileUUID)
	if err != nil {
		return err
	}
	if assignmentGeneration < 0 {
		return fleet.NewInvalidArgumentError("assignment_generation", "must be nonnegative")
	}
	return svc.ds.OpenframeReplaceWindowsProfileHosts(ctx, profileUUID, hostIDs, assignmentGeneration)
}

func (svc *Service) OpenframeListWindowsProfileStatus(ctx context.Context, profileUUID string) ([]fleet.OpenframeWindowsProfileHostStatus, error) {
	if _, err := svc.authorizeOpenframeWindowsProfile(ctx, fleet.ActionRead); err != nil {
		return nil, err
	}
	profileUUID, err := parseOpenframeWindowsProfileUUID(profileUUID)
	if err != nil {
		return nil, err
	}
	return svc.ds.OpenframeListWindowsProfileStatus(ctx, profileUUID)
}

func (svc *Service) OpenframeCountEnrolledWindowsProfileHosts(ctx context.Context, hostIDs []uint, includeHostIDs bool) (fleet.OpenframeWindowsProfileEnrollment, error) {
	if _, err := svc.authorizeOpenframeWindowsProfile(ctx, fleet.ActionRead); err != nil {
		return fleet.OpenframeWindowsProfileEnrollment{}, err
	}
	return svc.ds.OpenframeCountEnrolledWindowsProfileHosts(ctx, hostIDs, includeHostIDs)
}

func (svc *Service) OpenframeResendWindowsProfile(ctx context.Context, profileUUID string, hostID uint) error {
	if _, err := svc.authorizeOpenframeWindowsProfile(ctx, fleet.ActionWrite); err != nil {
		return err
	}
	profileUUID, err := parseOpenframeWindowsProfileUUID(profileUUID)
	if err != nil {
		return err
	}
	return svc.ds.OpenframeResendWindowsProfile(ctx, profileUUID, hostID)
}

// <<< OPENFRAME(windows-profile-hosts)
