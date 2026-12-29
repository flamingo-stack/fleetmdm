# FileVault required per Mac on Fleet Free (OpenFrame)

Upstream turns FileVault on per team and only on Premium. In the fork each Mac has its own requirement, the one of
[windows-disk-encryption.md](windows-disk-encryption.md): the same endpoints, the same table, the same rules for tenants.

Only in OpenFrame mode (`FLEET_OPENFRAME_MODE`) or shared mode; otherwise everything below is upstream's. The Mac has to
be enrolled in Fleet's MDM ([macos-enrollment.md](macos-enrollment.md)), with or without Apple Business Manager.

## The profile

- **One per tenant** (`openframeEnsureFileVaultProfiles`, `server/service/openframe_macos_disk_encryption.go`): every run
  of the Apple profile schedule stores the profile `com.fleetdm.fleet.mdm.filevault` ("Disk encryption") in each team that
  has a required Mac. It stays when the last requirement is lifted, and then reaches no Mac.
- **Its content** (`server/mdm/apple/mobileconfig/openframe_filevault.go`) follows Apple's public description of the
  payloads: FileVault on, deferred to the user's next login; the recovery key escrowed to Fleet, encrypted with the Apple
  SCEP CA certificate and not shown to the user; FileVault can't be turned off while the profile is installed.
- **Only required Macs get it.** Profiles are matched to hosts by team and label. The FileVault profile gets a label that
  exists only in memory (`openframeFileVaultLabelID`, above the range of `labels.id`), whose members are the Macs with
  `required = 1` in their own team. The match, the retries and the removal are upstream's.
- **Lifting the requirement** removes the profile. FileVault stays on, and the key stays readable.

## The recovery key

osquery reads the escrowed key, still encrypted, and Fleet stores it in `host_disk_encryption_keys` as upstream does.

- It is stored for a Mac that was ever required (`openframeOwnDiskEncryptionRequirement`), also after the requirement was
  lifted: FileVault is still on. When the requirement can't be read, the key isn't stored; osquery sends it again.
- A Mac that moves to another team loses its stored key (`cleanupDiskEncryptionKeysOnTeamChangeDB`): a team is a tenant.
  Upstream keeps it when the new team has a FileVault profile.
- `GET /hosts/{id}/encryption_key` is upstream's. A Mac's key has no `key_protector_id`.

## The result

The job `openframe_filevault_results` of the Apple profile schedule checks that new keys can be decrypted and brings the
Macs' rows in `openframe_host_disk_encryption` up to date (`OpenframeRecordFileVaultResults`). A row that is up to date
isn't written, so it adds no binlog event.

- `key_stored_at`: when the key was stored, while it can be decrypted and the disk is encrypted; otherwise NULL.
- `client_error`, only for a required Mac without such a key:
  - shared mode sends the enrolled Mac no profiles, because another host has its hardware uuid or it enrolled into another
    tenant ("Profiles stay in the tenant" in [macos-enrollment.md](macos-enrollment.md));
  - the profile failed: Apple's error;
  - the profile is installed, the disk is encrypted and there is no key: FileVault was on before it was required;
  - the key can't be decrypted.

Neither holds the key, so the table can be captured by the CDC connector.

## Known limits

- FileVault turns on when the user logs in next, or logs out. Until then there is neither a key nor an error.
- A Mac whose FileVault was already on doesn't escrow its key by itself. Upstream has fleetd install Escrow Buddy, which
  makes a new key at the next login; a fleetd that runs with updates disabled can't. Then someone has to
  run `sudo fdesetup changerecovery -personal` on the Mac; `client_error` says so.
- The status in `os_settings.disk_encryption` of host details is upstream's and follows the profile.

## Not verified on a real Mac yet

Turning FileVault on, the escrow of its key, and the removal of the profile.

## Tests

- `server/service/openframe_macos_disk_encryption_test.go`
- `server/service/osquery_utils/openframe_macos_disk_encryption_test.go`
- `server/datastore/mysql/openframe_macos_disk_encryption_test.go` (`MYSQL_TEST=1`)
