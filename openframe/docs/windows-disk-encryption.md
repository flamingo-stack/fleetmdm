# BitLocker required per host on Fleet Free (OpenFrame)

Upstream requires disk encryption per team and only on Premium. In the fork a team is a tenant, and a tenant
requires encryption for some of its customers only, so each Windows host has its own requirement.

Only in OpenFrame mode (`FLEET_OPENFRAME_MODE`) or shared mode; otherwise everything below is upstream's. Macs share the
requirement and its table, and differ in the rest: [macos-disk-encryption.md](macos-disk-encryption.md). Linux keeps the
team's setting, except the archived keys (below).

## Requirement

- `POST /api/_version_/fleet/disk_encryption/hosts` with `{"host_ids": [1, 2]}` requires the hosts to encrypt;
  `DELETE` on the same path with the same body lifts that. Both answer `{"hosts": <n>}`, the number of hosts they
  applied to, and can be repeated. Permission is the one for upstream's `POST /disk_encryption`, on the pinned team.
- `PUT` on the same path with `{"host_ids": [1, 2], "generation": 7, "max_lift": 10}` makes the list the full set of
  the tenant's hosts required to encrypt, Windows and Mac together: it requires the ones that are not yet and lifts every other host the
  tenant required, in one transaction. Hosts that stay required keep their row as it is. It answers
  `{"hosts": <n>, "added": <n>, "lifted": <n>}`: the hosts required after the call, how many of them were not before,
  and how many were lifted. Without a pin it covers every host, of any team. The body may be up to 2 MiB.
  - `host_ids` is required: a request without it is refused (422), so that a broken body never lifts every host.
    `[]` lifts them all.
  - `generation` is a nonnegative 64-bit integer, kept per tenant in `openframe_team_disk_encryption`
    (`migrations/openframe/20261212000001_AddDiskEncryptionGeneration.go`; team 0 for a request without a pin) in the
    same transaction. One lower than the last accepted is refused (409) and changes nothing; the last positive one
    again changes nothing and answers the current count, so a retry after a timeout is safe. An omitted or zero
    generation applies until the tenant has a positive one. Replacements of one tenant run one after another.
  - `max_lift`, when set, refuses (422) a call that would lift more hosts than that and changes nothing, the generation
    included. Adding hosts is not limited.
  - `POST` and `DELETE` don't read or move the generation: a caller of `PUT` uses `PUT` only.
- Hosts of another tenant, hosts that don't exist and hosts that run neither Windows nor macOS are dropped. In shared mode a
  call without a tenant is refused.
- `openframe_host_disk_encryption` (`migrations/openframe/20261201000001_AddHostDiskEncryptionTable.go`) keeps a row
  per host that was ever required, with the tenant it was required in. Lifting keeps the row with `required = 0`.
  A host moved to another tenant is not required there, and starts there without the old tenant's error and key
  time. The move lifts the old tenant's requirement in the same row, which keeps the old tenant: a consumer of the
  row sees the requirement end. Deleting the host deletes the row.

## Result

The same row keeps what fleetd reported, without the key, so that the table can be captured by the CDC connector and
`host_disk_encryption_keys`, which holds the keys, never has to be:

- `client_error`: fleetd's last error, empty when there is none. A failing fleetd reports it again every config cycle;
  a repeated error changes nothing in the row.
- `key_stored_at`: when the host's last key was stored, NULL before the first. An error keeps it.

Both are cleared where upstream deletes the key row, MDM re-enrollment and team change: after a wipe or a reinstall the
disk is another one. A required host's fleetd then sends a new key. Lifting the requirement keeps both. The archived key
stays readable after a re-enrollment, so NULL in `key_stored_at` does not mean that Fleet has no key.

## What follows it

- **fleetd** (`setDiskEncryptionNotifications`): a required host that is in MDM gets `EnforceBitLockerEncryption`
  under upstream's conditions; any other host does not, whatever the team's setting is, except a host whose key was read
  out to unlock it after a lock (`KeyReplaced`, [windows-lock.md](windows-lock.md)). Lifting never turns BitLocker off.
- **The key** (`SetOrUpdateDiskEncryptionKey`): stored for a host that was ever required, also after the requirement
  was lifted or the host left MDM. On a drive that was already encrypted fleetd removes the other recovery keys before
  it sends the new one, so a dropped key would leave none that opens the drive. Outside MDM only a key is taken: an
  error is refused, as upstream refuses everything.
- **The status** (`GetMDMWindowsBitLockerStatus`, `os_settings.disk_encryption` in host details): shown on Free for a
  required host, empty for any other. No startup PIN is ever required.

`GET /hosts/{id}/encryption_key` is upstream's. The host is fenced (`HostLite`), and in shared mode the key is
decrypted with the pair of the host's tenant.

## Key ID

The BitLocker recovery screen shows the first 8 characters of the Key ID of the recovery key it asks for, so that the
person at the PC and the technician who reads the key out can tell they have the same key.

- **fleetd** keeps the ID of the recovery password protector it adds, by the SHA-256 of its password, and sends it as
  `key_protector_id` with the key, also when it sends the key again. For a key it did not just add, it looks the ID up
  among the recovery password protectors of `C:` by their passwords. A lookup that fails is tried once more; when the ID
  still can't be read, the key goes without it.
- **The key** (`OpenframeSetOrUpdateDiskEncryptionKey`): a Windows host's ID is kept in `openframe_host_disk_encryption`
  (`key_protector_id`, upper case in braces) with `encrypted_key_sha256`, the SHA-256 of the key as stored. An ID that is
  not a key protector ID is dropped, never the key. A key without an ID, from an older fleetd, empties both. An error
  keeps them; they are cleared with `key_stored_at`.
- **`GET /hosts/{id}/encryption_key`** returns `key_protector_id` with the host's current key when the SHA-256 matches:
  never an ID of another key, and none with an archived key. The key is returned without it when the ID can't be read.

Neither column is secret, so the row stays capturable by CDC.

## Protection of a drive Windows encrypted by itself

Windows 11 can encrypt the drive on its own after a clean install and leave BitLocker protection off: the drive is fully
encrypted, but it opens without a key. fleetd rotates the recovery key of such a drive, which doesn't turn the protection
on.

- **When** (`openframeTurnProtectionOn`): after the rotated key is stored in Fleet, never before, so that a PC that asks
  for its recovery key can always be opened. fleetd turns the protection on (`EnableKeyProtectors`) only when the drive is
  fully encrypted with its protection off, and reads the status again afterwards.
- **Not without a TPM protector**: Windows would ask for the recovery key at every start. fleetd adds the protector when
  there is none; when Windows refuses, the protection stays off and fleetd logs why.
- **A failure** is tried again every hour, without a new key, also when Fleet no longer asks to encrypt.

## Archived keys

Without an archived key of the host itself, upstream returns one by hardware serial. In OpenFrame mode, and for a
request pinned to a tenant, it does not, on any platform: the serial can be another machine's, of the tenant or of
another one.

## Known limits

- A key stored before fleetd sent Key IDs has none until fleetd sends a key again: the next rotation, or the next
  encryption.

- A host that was deleted and enrolls again is a new host: it is not required, and its archived key stays under the old
  host and is not found. Requiring the new host makes fleetd send a new key.
- fleetd sends again a key that Fleet did not take only while the host is told to encrypt. A key that failed to
  reach Fleet is lost if the requirement is lifted, or the host leaves MDM, before the next try.
- The result is written after the key, not with it. Its write is retried on a deadlock or a lock timeout; if it
  fails, `key_stored_at` stays as it was until the next key.
- fleetd turns the protection on only after it rotated the key. A drive whose key is stored already and whose protection is
  off, e.g. suspended by an administrator, stays as it is until Fleet asks for a new key, such as after the key was read out
  to unlock the PC: that rotation turns the protection on too. The next try after a failure is kept in memory: a restart of
  fleetd drops it.
- Reading a key needs Windows MDM to be on for the tenant (`VerifyMDMWindowsConfigured`), as upstream.

## Tests

- `server/service/openframe_windows_disk_encryption_test.go`, `server/service/openframe_windows_disk_encryption_key_id_test.go`
- `server/datastore/mysql/openframe_windows_disk_encryption_test.go` (`MYSQL_TEST=1`)
- `server/datastore/mysql/migrations_openframe_test.go` `TestMigrateOpenframeDiskEncryptionKeyProtectorID` (`MYSQL_TEST=1`)
- `server/fleet/openframe_windows_disk_encryption_test.go`
- `orbit/pkg/update/openframe_bitlocker_key_id_test.go`, `orbit/pkg/update/openframe_bitlocker_protection_test.go`
- `orbit/pkg/bitlocker/openframe_protection_test.go`
