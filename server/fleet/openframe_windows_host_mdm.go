// >>> OPENFRAME(windows-host-mdm): MDM and BitLocker facts of every Windows host — openframe/docs/windows-host-mdm.md

package fleet

import (
	"net/http"
	"unicode/utf8"
)

// OpenframeHostWindowsMDM is what a Windows host reports about its MDM enrollment. A nil field is not known from this
// report and keeps the stored value.
type OpenframeHostWindowsMDM struct {
	Enrolled bool
	// MDMName is the MDM the host is enrolled in, WellKnownMDMFleet for this Fleet; empty when not enrolled.
	MDMName   string
	IsServer  *bool
	EditionID *string
}

// OpenframeHostBitLocker is the BitLocker state of the host's system drive as osquery's bitlocker_info reports it. Both
// are nil when BitLocker is not available on the host.
type OpenframeHostBitLocker struct {
	ConversionStatus *int
	ProtectionStatus *int
}

// OpenframeWindowsMDMEnrollErrorMaxLength is the most characters of an enrollment error kept.
const OpenframeWindowsMDMEnrollErrorMaxLength = 255

// OpenframeWindowsMDMEnrollError returns the error fleetd sent cut to OpenframeWindowsMDMEnrollErrorMaxLength characters.
func OpenframeWindowsMDMEnrollError(sent string) string {
	if utf8.RuneCountInString(sent) <= OpenframeWindowsMDMEnrollErrorMaxLength {
		return sent
	}
	return string([]rune(sent)[:OpenframeWindowsMDMEnrollErrorMaxLength])
}

// OpenframeOrbitPostWindowsMDMEnrollErrorRequest is why fleetd failed to enroll the host in Windows MDM.
type OpenframeOrbitPostWindowsMDMEnrollErrorRequest struct {
	OrbitNodeKey string `json:"orbit_node_key"`
	EnrollError  string `json:"enroll_error"`
}

func (r *OpenframeOrbitPostWindowsMDMEnrollErrorRequest) SetOrbitNodeKey(nodeKey string) {
	r.OrbitNodeKey = nodeKey
}

func (r *OpenframeOrbitPostWindowsMDMEnrollErrorRequest) OrbitHostNodeKey() string {
	return r.OrbitNodeKey
}

type OpenframeOrbitPostWindowsMDMEnrollErrorResponse struct {
	Err error `json:"error,omitempty"`
}

func (r OpenframeOrbitPostWindowsMDMEnrollErrorResponse) Error() error { return r.Err }
func (r OpenframeOrbitPostWindowsMDMEnrollErrorResponse) Status() int  { return http.StatusNoContent }

// <<< OPENFRAME(windows-host-mdm)
