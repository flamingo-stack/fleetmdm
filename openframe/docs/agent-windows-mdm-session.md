# Windows MDM enrollment waits for a user session

**Slug:** `OPENFRAME(agent-windows-mdm-session)` · **Files:** `orbit/pkg/update/execwinapi_windows.go`,
`orbit/pkg/update/notifications.go`, `orbit/pkg/update/openframe_windows_mdm_session.go`,
`orbit/pkg/update/openframe_windows_mdm_session_windows.go`

Windows refuses `RegisterDeviceWithManagement` with `0x80070525` while no user session is active, but only after it has
sent its discovery request to the server. Upstream calls it anyway, so every PC at the sign-in screen makes requests that
cannot succeed ([fleetdm/fleet#48931](https://github.com/fleetdm/fleet/issues/48931)). The fork first looks for a session
in the state `WTSActive` and makes no call without one, in every mode, not only with `--openframe-mode`.

| PC | Session state | Enrolls |
|---|---|---|
| Desktop open or screen locked | `WTSActive` | yes |
| Signed in, session disconnected | `WTSDisconnected` | no |
| Nobody signed in | `WTSConnected` (the console) | no |

Measured on Windows 11, apart from an active remote desktop session, which was not tested.

- orbit checks at every config poll (30 seconds), so a PC enrolls at the first poll after someone signs in.
- No session is not a failure. It neither starts, lengthens nor resets the wait after a failed call
  ([agent-windows-mdm-retry.md](agent-windows-mdm-retry.md)); a wait that is already running ends first.
- Nothing is reported to Fleet, so the PC stays pending. An error reported earlier stays until the PC enrolls.
- The log says at most once an hour that the PC waits for a session: `waiting to enroll Windows device, no user session is
  active`.
- If the check itself fails, orbit logs it and enrolls as upstream does.
- The check comes after the one for a Windows Server, which is found out with or without a session.
- Unenroll and migrate do not check, and neither do the check-ins of enrolled PCs, which Windows makes.

Upstream's zero-touch setup enrolls a new PC at the sign-in screen through its own `_fleetsetup` account
([fleetdm/fleet#62838](https://github.com/fleetdm/fleet/pull/62838)). It starts from the `0x80070525` that this check
prevents, so its PCs have to skip the check once that code is merged here. When upstream enrolls every PC without a
signed-in user (#48931), the check has to go.
