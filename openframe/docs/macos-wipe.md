# Mac wipe on Fleet Free (OpenFrame)

Upstream wipes Macs on Premium only. The fork does it on Free with the same Apple MDM command, `EraseDevice`
(`POST /api/_version_/fleet/hosts/{id}/wipe`, `server/service/scripts.go`, `server/service/openframe_macos_wipe.go`,
`server/mdm/apple/openframe_device_wipe.go`). It works for any MDM enrollment except a personal one, with or without
Apple Business Manager.

Only in OpenFrame mode (`FLEET_OPENFRAME_MODE`) or shared mode; otherwise a Mac answers 402 as upstream.

## Request

Refused:

- without permission to run MDM commands on the host's team (403); another tenant's host is 404;
- when Apple MDM isn't configured (400) or the Mac isn't enrolled in Fleet's MDM (422);
- for a personal Mac (User Enrollment), as Apple forbids the command there (422);
- when the command could reach another Mac (422; see "One Mac");
- with a pending lock or wipe, or when the host is locked (422) or wiped (409). Of concurrent requests one is queued, and
  a lock and a wipe requested at the same time don't replace each other (`openframeRefuseQueuedMacOSAction`).

`wiped_host` is recorded with the request. A push that fails doesn't fail the wipe: the command is queued, and Fleet
pushes again to devices with pending commands.

The command's `ObliterationBehavior` is `ObliterateWithWarning`, not upstream's `Default`. If "Erase All Content and
Settings" can't run, a Mac erases itself the old way with both, but with `Default` it answers with an error first, and
a wipe recorded as failed would have happened.

## One Mac

The command goes to a hardware UUID, not to a host. It is queued only if no other host of any tenant has that UUID and, in
shared mode, the device's MDM enrollment records the host's tenant, as for the lock ([macos-lock.md](macos-lock.md)).

Before it is sent, a wipe is checked again on the primary (`OpenframeCheckMacOSWipeDelivery`, from the store nanomdm takes
the next command from). It is sent only while a host still has it recorded and the UUID still names that one host.
Otherwise it is dequeued, cleared on the host and recorded as `failed_wipe`; it never comes back on its own. The Mac gets the next command of its queue in the same check-in. So a tenant
that knows another's hardware UUID can block or cancel its wipe by enrolling a host with it, as on Windows: a wipe can't
be undone.

Deleting the host cancels its wipe. Nothing is recorded, as the host is gone. A lost Mac has to keep its host until it is
wiped.

## Result

An acknowledged command makes the host wiped, cancels its upcoming activities and records `completed_wipe`: the Mac
accepted the command and is erasing itself. An error clears the pending wipe and records `failed_wipe` with Apple's error in
`detail`; the upcoming activities stay. A wipe that has reached the Mac can't be cancelled.

The Mac's MDM requests name no tenant. The host of an answer is found by the command it answers, not by its UUID, and the
activity is recorded in that host's tenant. A Mac that repeats its answer records `completed_wipe` again.

Enrolling the agent or MDM again after the wipe clears the wiped state.

## A lock or a wipe that will not happen

- Agent re-enrollment (orbit, osquery): upstream forgets the host's lock and wipe while the commands stay queued. The fork
  keeps them until the Mac answers (`openframeClearHostMDMActionsOnReenroll`).
- MDM enrollment that starts again or is renewed (`Authenticate`), or ends (`CheckOut`): the Mac gets no command queued
  before that. An unanswered lock is recorded as `failed_lock` and an unanswered wipe as `failed_wipe`, with the reason in
  `detail` (`OpenframeCancelLostMacOSCommands`). A Mac that was erased but never answered is recorded as failed, too.

## Not verified on a real Mac yet

- the whole wipe;
- whether an Intel Mac without the T2 chip asks for the command's `PIN` after the wipe. Fleet generates it as upstream
  does; it is only in the payload of the MDM command.

## Tests

- `server/service/openframe_macos_wipe_test.go`
- `server/mdm/apple/openframe_device_wipe_test.go`
- `server/datastore/mysql/openframe_macos_wipe_test.go` (`MYSQL_TEST=1`)
