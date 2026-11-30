// >>> OPENFRAME(windows-wipe): a Windows wipe in OpenFrame mode and the activity of one the device accepted — openframe/docs/windows-wipe.md

package fleet

import (
	"context"
	"strings"
)

// OpenframeWindowsWipeLocURI is the RemoteWipe node of a Windows wipe command, with or without a leading dot.
const OpenframeWindowsWipeLocURI = "/Device/Vendor/MSFT/RemoteWipe/"

// OpenframeWindowsWipeEnabled reports whether Fleet Free wipes Windows hosts, with the OpenFrame checks of which
// device a wipe reaches. Shared mode counts as OpenFrame mode: the two are separate settings.
func OpenframeWindowsWipeEnabled(ctx context.Context) bool {
	return IsOpenframeModeContext(ctx) || IsOpenframeSharedMode()
}

func OpenframeIsWindowsWipe(targetLocURI string) bool {
	return strings.Contains(targetLocURI, OpenframeWindowsWipeLocURI)
}

// OpenframeWindowsWipe is a wipe queued for a Windows MDM enrollment and the host it was requested for. HostID is zero
// when no host has it recorded, e.g. the host was deleted.
type OpenframeWindowsWipe struct {
	CommandUUID    string `db:"command_uuid"`
	EnrollmentID   uint   `db:"enrollment_id"`
	TeamID         *uint  `db:"team_id"`
	HostID         uint   `db:"host_id"`
	HostUUID       string `db:"host_uuid"`
	ComputerName   string `db:"computer_name"`
	Hostname       string `db:"hostname"`
	HardwareModel  string `db:"hardware_model"`
	HardwareSerial string `db:"hardware_serial"`
	Platform       string `db:"platform"`
}

func (w OpenframeWindowsWipe) Host() *Host {
	return &Host{
		ID:             w.HostID,
		UUID:           w.HostUUID,
		TeamID:         w.TeamID,
		ComputerName:   w.ComputerName,
		Hostname:       w.Hostname,
		HardwareModel:  w.HardwareModel,
		HardwareSerial: w.HardwareSerial,
		Platform:       w.Platform,
	}
}

// OpenframeWindowsWipeFilter selects the unanswered wipes of one MDM enrollment (by the device's MDM device id or
// hardware id) or of every enrollment of the team, or of none outside shared mode, with the host uuid, except the one
// with ExceptMDMHardwareID. Empty fields select nothing.
type OpenframeWindowsWipeFilter struct {
	MDMDeviceID   string
	MDMHardwareID string
	HostUUID      string
	TeamID        *uint

	ExceptMDMHardwareID string
}

type ActivityTypeOpenframeWipeCompletedHost struct {
	HostID          uint   `json:"host_id"`
	HostDisplayName string `json:"host_display_name"`
	HostPlatform    string `json:"host_platform"`
}

func (a ActivityTypeOpenframeWipeCompletedHost) ActivityName() string {
	return "completed_wipe"
}

func (a ActivityTypeOpenframeWipeCompletedHost) HostIDs() []uint {
	return []uint{a.HostID}
}

func (a ActivityTypeOpenframeWipeCompletedHost) WasFromAutomation() bool {
	return true
}

// <<< OPENFRAME(windows-wipe)
