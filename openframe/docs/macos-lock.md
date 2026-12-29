# Mac lock and unlock on Fleet Free (OpenFrame)

Upstream locks Macs on Premium only. The fork does it on Free with the same Apple MDM command, `DeviceLock`: the Mac
restarts and asks for a 6-digit PIN that Fleet generated. Apple has no unlock command for a Mac: someone types the PIN
at the Mac, and Fleet notices when the Mac checks in again.

Only in OpenFrame mode (`FLEET_OPENFRAME_MODE`) or shared mode, and only for Macs; otherwise the request goes to
upstream's `LockHost` and `UnlockHost` (402 on Free).

## Lock

`POST /api/_version_/fleet/hosts/{id}/lock`, with an optional body `{"message": "..."}`
(`server/service/openframe_macos_lock.go`, `server/mdm/apple/openframe_device_lock.go`). The message follows the rules
of [windows-lock.md](windows-lock.md) and is sent as the command's `Message`.

Refused:

- without permission to run MDM commands on the host's team (403); another tenant's host is 404;
- when Apple MDM isn't configured (400) or the Mac isn't enrolled in Fleet's MDM (422);
- for a personal Mac (User Enrollment), as Apple forbids the command there (422). Any other enrollment will do, with or
  without Apple Business Manager;
- for a Mac with Apple silicon on macOS before 11.5, which the command deactivates instead of locking, or whose macOS
  version Fleet doesn't know yet (422);
- when the command could reach another Mac (422; see "Tenancy");
- with a pending lock or wipe, or when the host is locked (422) or wiped (409). Of two concurrent locks one is queued.

The answer never has the PIN, also with `view_pin`. `locked_host` is recorded with the request. A push that fails
doesn't fail the lock: the command is queued, and Fleet pushes again to devices with pending commands.

When the Mac answers the command, `completed_lock` is recorded, or `failed_lock` with Apple's error in `detail`; a
failure clears the pending lock.

A pending lock and its PIN stay when the agent enrolls again, as the lock is still queued. A lock lost with the Mac's MDM
enrollment is recorded as `failed_lock` ([macos-wipe.md](macos-wipe.md)).

## Unlock PIN

`POST /api/_version_/fleet/hosts/{id}/unlock` answers with `unlock_pin` for a Mac that is locked or has a pending lock,
as a Mac can lock without its answer reaching Fleet. Each request records `read_host_unlock_pin` with the user first;
if that fails, there is no PIN in the answer. It needs the same permission as the lock. A Mac that isn't locked is 422.

`device_status` and `pending_action` of the answer are the host's own. Nothing is stored: upstream's `unlock_ref` on a
lock that is still pending would let the Mac's next check-in clear the PIN before the Mac gets the lock.

The PIN is in the `DeviceLock` command itself, so the MDM command results leave out the payload of these commands.

A locked Mac that checks in at least a minute after it answered the lock was unlocked: its lock and PIN are cleared, on
the terms of upstream's `CleanAppleMDMLock`, and `unlocked_host` is recorded with no user.

## Tenancy

The request reads the host through the fenced `Host`. The command goes to a hardware UUID, not to a host, so it is
queued only if no other host of any tenant has that UUID and, in shared mode, the device's MDM enrollment records the
host's tenant (`nano_devices.enroll_team_id`). An enrollment without a tenant is refused: MDM has to be turned off and
on again on the Mac.

The Mac's MDM requests name no tenant. The host of an answer is found by the command it answers, and the activity is
recorded in that host's tenant.

## Not verified on a real Mac yet

- the message on the lock screen, its line breaks and characters outside ASCII;
- that a locked Mac sends no check-in before the PIN is typed.

## Tests

- `server/service/openframe_macos_lock_test.go`
- `server/fleet/openframe_macos_lock_test.go`
- `server/mdm/apple/openframe_device_lock_test.go`
- `server/datastore/mysql/openframe_macos_lock_test.go` (`MYSQL_TEST=1`)
