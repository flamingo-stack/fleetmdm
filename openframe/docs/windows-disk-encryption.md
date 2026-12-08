# BitLocker required per host on Fleet Free (OpenFrame)

Upstream requires disk encryption per team and only on Premium. In the fork a team is a tenant, and a tenant
requires encryption for some of its customers only, so each Windows host has its own requirement.

Only in OpenFrame mode (`FLEET_OPENFRAME_MODE`) or shared mode; otherwise everything below is upstream's. macOS
and Linux keep the team's setting, except the archived keys (below).

## Requirement

- `POST /api/_version_/fleet/disk_encryption/hosts` with `{"host_ids": [1, 2]}` requires the hosts to encrypt;
  `DELETE` on the same path with the same body lifts that. Both answer `{"hosts": <n>}`, the number of hosts they
  applied to, and can be repeated. Permission is the one for upstream's `POST /disk_encryption`, on the pinned team.
- Hosts of another tenant, hosts that don't exist and hosts that don't run Windows are dropped. In shared mode a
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

## Archived keys

Without an archived key of the host itself, upstream returns one by hardware serial. In OpenFrame mode, and for a
request pinned to a tenant, it does not, on any platform: the serial can be another machine's, of the tenant or of
another one.

## Known limits

- A host that was deleted and enrolls again is a new host: it is not required, and its archived key stays under the old
  host and is not found. Requiring the new host makes fleetd send a new key.
- fleetd sends again a key that Fleet did not take only while the host is told to encrypt. A key that failed to
  reach Fleet is lost if the requirement is lifted, or the host leaves MDM, before the next try.
- The result is written after the key, not with it. Its write is retried on a deadlock or a lock timeout; if it
  fails, `key_stored_at` stays as it was until the next key.
- Reading a key needs Windows MDM to be on for the tenant (`VerifyMDMWindowsConfigured`), as upstream.

## Tests

- `server/service/openframe_windows_disk_encryption_test.go`
- `server/datastore/mysql/openframe_windows_disk_encryption_test.go` (`MYSQL_TEST=1`)
