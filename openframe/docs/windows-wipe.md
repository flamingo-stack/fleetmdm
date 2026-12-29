# Windows wipe on Fleet Free (OpenFrame)

Upstream's Free `WipeHost` wipes only Android hosts. The fork's also wipes Windows hosts, over Windows
MDM (`POST /api/_version_/fleet/hosts/{id}/wipe`, `server/service/scripts.go`,
`server/service/openframe_windows_wipe.go`), and Macs ([macos-wipe.md](macos-wipe.md)). Other platforms still answer 402, and a RemoteWipe custom
command (`SyncMLCmd.IsPremium`) still needs Premium, and is refused in OpenFrame mode, where a wipe goes only
through the host's wipe action and its checks.

Only in OpenFrame mode (`FLEET_OPENFRAME_MODE`) or shared mode; otherwise Windows answers 402 as upstream.

## Request

- The checks are Android's: permission to run MDM commands on the host's team, MDM on for the host (422),
  no pending lock, unlock or wipe and not locked (422), not wiped already (409). With Windows MDM off in
  the config (the tenant's in shared mode) it answers 400. Another tenant's host is 404.
- The command is an `<Exec>` on `./Device/Vendor/MSFT/RemoteWipe/<type>`: `doWipeProtected` by default, or
  `windows.wipe_type` of the body (`doWipe`, `doWipeProtected`). It is queued by upstream's
  `WipeHostViaWindowsMDM`, and `wiped_host` is recorded when it is queued, as for Android.

## One device

The command is resolved by hardware uuid, so `WipeHostViaWindowsMDM` first locks the host's enrollment and,
in the same transaction (`server/datastore/mysql/openframe_windows_wipe.go`), refuses:

- an empty uuid, or one another host has, of the same tenant (a cloned machine, or a host left from a reinstall
  that came back as a new host: delete it) or of another (the machine may
  have moved there: its old host and MDM enrollment stay until the old tenant deletes the host). A tenant that
  knows another's hardware uuid can so block its wipe; a wipe can't be undone (422);
- a uuid with more than one MDM enrollment in the tenant: two machines share it. The other one has to be
  disconnected from MDM in its Windows settings; Fleet can't turn MDM off for a Windows host (422);
- no MDM enrollment (422), a wipe already queued (422) or already done (409). Of concurrent requests one is
  queued: of two wipes answered in one message only one would get its result recorded.

A machine that comes back to the same host with a new hardware id leaves such a second enrollment behind, and its wipe
stays refused: nothing removes the old one, not even deleting the host. This is on purpose. The old enrollment can be
another machine's: machines cloned after openframe-client was installed share the machine id and the host, too, and the
wipe would go to the one that enrolled last. Which of the two it is can't be told from what Fleet stores: an enrollment
that gets no command, as the older one, leaves no trace of its sessions.

Before it is sent, a wipe is checked again on the primary (`OpenframeCheckWindowsWipeDelivery`, from
`getPendingMDMCmds`). It is sent only while the device has not answered it, the host it was requested for has it
recorded and is in the enrollment's tenant, and the uuid still has that one host and one enrollment. Otherwise it
is cancelled: dequeued, cleared on the host and recorded as `failed_wipe`. It never comes back on its own, e.g.
when the other tenant deletes its host. So a tenant that knows another's hardware uuid can cancel its queued wipe, too,
by enrolling a host with it.

## Result

As upstream: a 2xx status from the device makes the host wiped and cancels its upcoming activities; any other
status clears the pending wipe and records `failed_wipe`. A wipe that has reached the device can't be cancelled.
Re-enrolling the device in MDM clears the wiped state.

Upstream records nothing when the device accepts the wipe. The fork records `completed_wipe`
(`server/fleet/openframe_windows_wipe.go`), with the same details as `failed_wipe`, before the upcoming activities
are cancelled. "Completed" means the device accepted the command and is resetting. A device that repeats its answer
records it again.

Both results name the host the wipe was requested for (`MDMWindowsWipeResult.OpenframeWipe`, read in the
transaction that stores the answer), not one found by uuid, and are recorded even when the device has dropped the
request. The device's management request is not pinned, and `activity_past.team_id` comes from the pin, so in shared
mode they are recorded pinned to the device's tenant; unpinned, the CDC consumer would drop them.

## A wipe that will not happen

- Agent re-enrollment (orbit, osquery): upstream clears the host's wipe while the command stays queued, so the
  device is wiped with nothing recorded. The fork keeps an unanswered wipe of a Windows host
  (`openframeClearHostMDMActionsOnReenroll`).
- MDM re-enrollment or unenrollment: an unanswered wipe is lost with the enrollment and recorded as `failed_wipe`
  (`openframeFailLostWindowsWipes`). A device that was reset but never answered is recorded as failed, too, and so is
  one whose answer arrives in the moment its enrollment is removed.
- MDM enrollment of the host with a new hardware id: its other enrollments stay, and an unanswered wipe of theirs is
  recorded as `failed_wipe` once the new one is stored (`openframeFailReplacedWindowsWipes`). An enrollment that is
  refused, or fails before that, ends no wipe of theirs.
- Host deletion cancels its wipe: it is not sent any more. Nothing is recorded, as the host is gone. A lost laptop
  has to keep its host until it is wiped.

## Tests

- `server/service/openframe_windows_wipe_test.go`
- `server/datastore/mysql/openframe_windows_wipe_test.go` (`MYSQL_TEST=1`)
