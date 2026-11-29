// >>> OPENFRAME(windows-wipe): the activity of a wipe the Windows device accepted — openframe/docs/windows-wipe.md

package fleet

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
