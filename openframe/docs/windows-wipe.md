# Windows wipe on Fleet Free (OpenFrame)

Upstream's Free `WipeHost` wipes only Android hosts. The fork's also wipes Windows hosts, over Windows
MDM (`POST /api/_version_/fleet/hosts/{id}/wipe`, `server/service/scripts.go`,
`server/service/openframe_windows_wipe.go`). Other platforms still answer 402, and a RemoteWipe custom
command (`SyncMLCmd.IsPremium`) still needs Premium.

## Request

- The checks are Android's: permission to run MDM commands on the host's team, MDM on for the host (422),
  no pending lock, unlock or wipe and not locked (422), not wiped already (409). With Windows MDM off in
  the config (the tenant's in shared mode) it answers 400. Another tenant's host is 404.
- The command is an `<Exec>` on `./Device/Vendor/MSFT/RemoteWipe/<type>`: `doWipeProtected` by default, or
  `windows.wipe_type` of the body (`doWipe`, `doWipeProtected`). It is queued by upstream's
  `WipeHostViaWindowsMDM`, and `wiped_host` is recorded when it is queued, as for Android.

## One device

The command is resolved by hardware uuid. In OpenFrame mode `WipeHostViaWindowsMDM` first refuses (422),
in the same transaction, a host with an empty uuid or one another host of its team shares, and a host
with no Windows MDM enrollment to queue for (`server/datastore/mysql/openframe_windows_wipe.go`). In
shared mode the enrollment is the pinned tenant's only, and a host of another tenant with the same uuid
does not count (`mysql-multitenancy-feature.md`).

## Result

As upstream: a 2xx status from the device makes the host wiped and cancels its upcoming activities; any
other status clears the pending wipe and records `failed_wipe`. A wipe that has reached the device can't
be cancelled. Re-enrolling the device clears the wiped state.

Upstream records nothing when the device accepts the wipe. In OpenFrame mode the fork records
`completed_wipe` (`server/fleet/openframe_windows_wipe.go`), with the same details as `failed_wipe`, before
the upcoming activities are cancelled. "Completed" means the device accepted the command and is resetting. A
device that repeats its answer records it again.

The device's management request is not pinned, and `activity_past.team_id` comes from the pin, so in shared
mode both `completed_wipe` and `failed_wipe` are recorded pinned to the device's tenant; unpinned, the CDC
consumer would drop them.

## Tests

- `server/service/openframe_windows_wipe_test.go`
- `server/datastore/mysql/openframe_windows_wipe_test.go` (`MYSQL_TEST=1`)
