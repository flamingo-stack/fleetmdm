# Windows lock on Fleet Free (OpenFrame)

Upstream locks Windows hosts on Premium only, with a script that disables local accounts. The fork's lock on Free
is a hard lock with BitLocker: the system drive is forced into recovery and the PC restarts to the BitLocker
recovery screen. It starts again only with the drive's recovery key, which Fleet holds. There is no unlock command:
someone types the key at the PC, and Fleet notices when the PC checks in again.

Only in OpenFrame mode (`FLEET_OPENFRAME_MODE`) or shared mode, and only for Windows hosts; Macs have their own lock
([macos-lock.md](macos-lock.md)), any other request goes to upstream's `LockHost` (402 on Free).

## Request

`POST /api/_version_/fleet/hosts/{id}/lock`, with an optional body `{"message": "..."}`
(`server/service/scripts.go`, `server/service/openframe_windows_lock.go`). The message, up to 240 characters, may have
line breaks (`\n` or `\r\n`, each counted as one character) and no other control characters. It is set as the custom
message of the recovery screen, its lines joined with Windows line breaks.

Refused:

- without permission to run MDM commands on the host's team (403); another tenant's host is 404;
- when fleetd doesn't run scripts on the host (`scripts_enabled` not true, or no fleetd) (422);
- with a pending lock, unlock or wipe, or when the host is locked (422) or wiped (409);
- when Fleet has no current recovery key for the host that it can decrypt (422, "Lock needs BitLocker"). An archived
  key is not used: it may be of another disk. Windows MDM doesn't have to be on for the host, but the tenant's WSTEP
  pair has to decrypt the key;
- while the key read out to unlock the PC the last time is being replaced (422, "being replaced"; see "New key after
  the unlock").

The lock is queued as an internal script with upstream's `lock_ref`, so the host's status is upstream's: pending lock
until fleetd reports the result, locked once it reports exit code 0. The host's lock, unlock and wipe references are
read before its status is checked, and the lock is queued only if they are still the same, in one transaction under
the host's row lock (`OpenframeLockWindowsHostViaScript`): of two concurrent locks one is queued, the other answers
422. `locked_host` is recorded with the request.

## The lock script

It runs on the PC as SYSTEM, in PowerShell, and on `%SystemDrive%`. Each request gets its own id.

1. exits 0 if this request's lock ran on the PC already (`BitLockerLastLockId` under `HKLM\SOFTWARE\OpenFrame`, kept
   after the unlock). fleetd keeps no record of the scripts it ran: when the result of a lock is lost before the
   restart, fleetd runs the script again once the PC is back, and it must not lock the PC a second time;
2. checks that BitLocker protects the drive (exit 2);
3. checks that one of the drive's recovery passwords is the key Fleet holds: the script carries its SHA-256, never
   the key (exit 3). A locked PC that Fleet's key doesn't open could not be started again;
4. refuses a drive with a TPM protector that has a PIN or a startup key, which the lock would delete and the unlock
   couldn't restore (exit 4);
5. records under `HKLM\SOFTWARE\OpenFrame\BitLockerLock` whether the drive had a TPM protector and the recovery message
   policy it replaces. A record left by a lock that didn't finish is kept, and its message is restored when the new
   lock has none. A record left by an unlock without the TPM protector (`Unlocked` = 1) keeps only that the drive had
   one: the message policy is recorded again;
6. sets the message, if any, as the recovery message policy (`HKLM\SOFTWARE\Policies\Microsoft\FVE`,
   `RecoveryKeyMessageSource` = 2 and `RecoveryKeyMessage`). The message reaches the script in base64, so nothing in
   it runs;
7. registers the startup task `\OpenFrame\BitLocker unlock` (SYSTEM), which runs the unlock script below, carried in
   the task as an encoded command and not as a file, and creates the volatile key
   `HKLM\SOFTWARE\OpenFrame\BitLockerLockBoot`, which Windows drops at restart (exit 6 if either fails);
8. runs `manage-bde -forcerecovery`, which also deletes the drive's TPM protectors (exit 5 if it fails, with the
   message, the record, the task and the volatile key undone). Its error output doesn't end the script;
9. checks that the drive now opens only with its recovery key: BitLocker protection is on and no TPM protector is
   left. `-forcerecovery` can report success with the protection suspended, as on a PC whose drive Windows encrypted by
   itself: it refuses to delete the TPM protector as the last key, suspends the protection and deletes it then. The PC
   would start without a key while Fleet shows it locked. The script turns the protection on again (`Resume-BitLocker`);
   if the drive still opens without its key, it adds the TPM protector back, tries once more to turn the protection on,
   as it was before the lock, undoes the lock as in step 8 and exits 7, without a restart. A TPM protector that can't be
   added back, or protection that can't be turned on, is left to the startup task, as after an unlock;
10. records the request's id, restarts the PC in 30 seconds, closing open apps, and exits 0, so that fleetd reports
   the result before it.

A failed lock clears the pending lock and records `failed_lock` with the exit code; a lock that succeeded records
`completed_lock` (`server/fleet/openframe_windows_lock.go`).

## Unlock

The unlock script runs twice over: on the PC at the first start after the recovery key was typed, from the startup
task, so the TPM protector comes back even when fleetd doesn't or the host's lock was cleared in Fleet (an agent
re-enrollment clears it); and from Fleet, which confirms the unlock and marks the host unlocked.

When a locked Windows host checks in (orbit config) at least 2 minutes after its lock succeeded, someone has typed the
recovery key. The fork then queues the internal unlock script with upstream's `unlock_ref` (`OpenframeQueueWindowsUnlock`,
`server/datastore/mysql/openframe_windows_lock.go`), unless an unlock or a wipe is pending. A failed attempt is tried
again 15 minutes later, then after twice as long each time, up to a day (`OpenframeWindowsUnlockDue`). The host's row
is locked while the script is queued, so concurrent check-ins queue one.

The script:

1. exits 0 if no lock is recorded on the PC, e.g. as the startup task has unlocked it already, and removes the task;
2. exits 10 if the volatile key is there: the PC hasn't restarted since the lock, e.g. as someone cancelled the
   restart with `shutdown /a`. The host stays locked, the drive goes to recovery at the next restart, and nothing is
   recorded;
3. adds a TPM protector back if the drive had one, as `-forcerecovery` deleted it and Windows would otherwise ask for
   the key at every start, and turns the protection on if a lock that failed with exit 7 left it suspended;
4. restores the recovery message policy and removes the record, the volatile key and the startup task. A PC that had no
   such policy keeps `RecoveryKeyMessageSource` = 1, the default message: Windows copies the message to the boot data
   (`fverecoverymessage` of the boot manager), and only a policy that asks for the default message clears it there.
   Without it the recovery screen would go on saying the PC is locked. If the policy key was removed since the lock, the
   script creates it, and Windows clears the message when its BitLocker service next starts.

A TPM protector that can't be added back, e.g. as a bootable CD or DVD is in the drive or the TPM is off, doesn't fail
the unlock: the key was typed and the PC started, so the script says so in its output and exits 0. The PC asks for the key at every start until
it has the protector. Protection that can't be turned on is treated the same. The record, marked `Unlocked`, and the startup task stay, and each start tries again; fleetd also
tries when it replaces the key, which it does without a TPM too. A new lock that fails with exit 5, 6 or 7 leaves both. If the failure kept the host locked, its key, already
read out, would stay valid, and lock and wipe would be refused until the TPM worked.

Exit code 0 makes the host unlocked, as upstream, and records `unlocked_host` with no user. Any other failure than
exit 10 records `failed_unlock` with the exit code.

Wipe is refused while a host is locked, by upstream's checks. Fleet can't turn MDM off for a Windows host.

## New key after the unlock

The recovery key was read out to the person at the PC, so it is replaced once the unlock is confirmed. When the
unlock script reports exit code 0, the host's current key is marked not decryptable
(`OpenframeReplaceWindowsRecoveryKey`). The PC is then encrypted without a key Fleet can read, so its next orbit config
tells fleetd to enforce BitLocker (`EnforceBitLockerEncryption`), also when the host isn't required to encrypt any more
(`OpenframeDiskEncryption.KeyReplaced`). fleetd finds the drive fully encrypted and rotates the key, as upstream does
for a drive encrypted before Fleet: it adds a new recovery password, removes the old ones, adds a TPM protector if there
is none, and sends the new key, which is stored as decryptable and ends the replacement.

Until then the old key stays readable through `GET /hosts/{id}/encryption_key` and the host's BitLocker status is
`enforcing`; a lock is refused. A rotation that fails is reported by fleetd as a client error and tried again. fleetd is
told to rotate only while the host is in Windows MDM: a PC that leaves MDM before it rotated keeps the old key, and its
lock is refused until it is back in MDM and has sent a new one.

## Scripts in OpenFrame mode

fleetd on Windows runs scripts only when started with `--enable-scripts`, so OpenFrame has to start it with that flag;
without it the lock is refused. In
OpenFrame and shared mode the fork then refuses every script that isn't Fleet's own (`openframeRefuseScript`, in
upstream's `insertNewHostScriptExecution`): a user's or a batch's script is refused (422) and not queued, and a policy's script
is not queued when the policy starts failing (`processScriptsForNewlyFailingPolicies`), so it logs no error.
Internal scripts (lock, unlock, upstream's internal cleanups) and software installs and uninstalls are not affected.

## Tenancy

The lock reads the host through the fenced `Host`, so another tenant's host is 404, and decrypts the key with the
host's tenant's WSTEP pair. The unlock is queued for the host that authenticated the check-in, and its result is
recorded in that request's tenant.

## Not verified on a real PC yet

- how the recovery screen shows line breaks and characters outside ASCII. Microsoft says pre-boot doesn't support all
  characters and languages; it says nothing about line breaks;
- the key rotation after the unlock on a drive whose TPM protector the lock removed;
- the startup task, the volatile key (`RegistryOptions.Volatile` needs .NET Framework 4.6 or later) and
  `Add-BitLockerKeyProtector` at startup;
- a lock whose result is lost before the restart stays pending lock in Fleet until fleetd runs it again after the
  unlock, which then reports it done.

## Tests

- `server/service/openframe_windows_lock_test.go`
- `server/datastore/mysql/openframe_windows_lock_test.go` (`MYSQL_TEST=1`)
