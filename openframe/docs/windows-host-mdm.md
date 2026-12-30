# MDM and BitLocker facts of every Windows host (OpenFrame)

Fleet keeps a Windows host's MDM enrollment in `host_mdm` and its BitLocker state in `host_disks`. Neither has the
host's team, `host_disks` is rewritten on every detail refresh, and some facts are not kept at all: the edition
(Windows Home), why fleetd failed to enroll the PC, and when the PC last called the MDM server. The fork keeps them in
`openframe_host_mdm`, one row per Windows host with its tenant team, written only when a fact changes, so that the
table can be captured by the CDC connector. Macs have rows in the same table: [macos-enrollment.md](macos-enrollment.md).

Written only in shared mode with Windows MDM on (`mdm.windows_enabled_and_configured`, which
`FLEET_OPENFRAME_INSTANCE_WINDOWS_MDM_ENABLED` sets). Otherwise everything below is upstream's: the `mdm_windows` query
does not read `EditionID`, nothing is written to the table, the enrollment error endpoint and the check-in record
nothing, and the migration leaves the table empty.

## The table

`openframe_host_mdm` (`migrations/openframe/20261215000001_AddHostMDMTable.go`):

| Column | Written by | When |
|---|---|---|
| `team_id` | every write below, from `hosts.team_id` | also when the host moves to another team |
| `mdm_enrolled`, `mdm_name` | `mdm_windows` detail query; Windows MDM enrollment | NULL until the host first reports; `mdm_name` is `Fleet` for this Fleet, empty when not enrolled |
| `is_server` | `mdm_windows` detail query (`InstallationType`) | NULL until reported |
| `windows_edition_id` | `mdm_windows` detail query (`EditionID`, e.g. `Core` for Home) | |
| `enroll_error`, `enroll_error_at` | `POST /api/fleet/orbit/windows_mdm_enroll_error` | the time is of the first report of that error; enrolling in this Fleet clears both |
| `bitlocker_conversion_status`, `bitlocker_protection_status` | `disk_encryption_windows` detail query (`bitlocker_info` of `C:`) | as osquery reports them; NULL when BitLocker is not available, protection NULL when unknown |
| `last_mdm_checkin_at` | a trusted Windows MDM management session | at most once every 15 minutes |

- A write that changes nothing changes nothing in the row, `updated_at` included, so a detail refresh that finds the
  same facts adds no binlog event.
- The fork's writes run after upstream's: a failed upstream write is not followed by them.
- The host's row is deleted with the host and when a Windows host re-enrolls as another platform.
- Where the stored app config has Windows MDM on, the migration fills a row for every Windows host from `host_mdm`
  and `host_disks`, so that a host has its last known state before it next reports. Turned on later, the rows fill as
  the hosts report. `bitlocker_conversion_status` is filled only for a fully encrypted disk: `host_disks`
  does not tell a disk being encrypted from one that is not.
- The table holds no key material.

## Enrollment error

fleetd that fails to enroll the PC in Windows MDM (not a Windows Server) sends the error to
`POST /api/fleet/orbit/windows_mdm_enroll_error` with `{"enroll_error": "..."}`, authenticated by its orbit node key.
fleetd sends the same error again at most once an hour, another error at once. It sends only with a failed attempt, and
failed attempts are up to an hour apart ([agent-windows-mdm-retry.md](agent-windows-mdm-retry.md)). The server keeps the
first 255 characters. Fleet servers without the endpoint answer 404, which fleetd logs.

Windows tells fleetd nothing of why Fleet refused an enrollment, only the code `0x80180008`. So Fleet itself records the
reason of its refusal in `enroll_error`, starting with `Fleet refused the enrollment: `, and fleetd's report with that
code does not replace it. A report with another error does.

## Check-in

A trusted management session (the device certificate names the device) records the check-in; the rekey step, which
has no credential check, records nothing. It records the check-in of the host that the enrollment's `host_uuid` names in the tenant of the
session. Without a tenant nothing is recorded. Windows polls every minute until fleetd can wake it, then every
8 hours (`windowsMDMRelaxedPollIntervalMinutes`), so a check-in hours ago is normal for a healthy PC.
