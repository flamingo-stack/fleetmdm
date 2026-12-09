# Windows profile assignments

Shared Fleet exposes a tenant-pinned Free API under `/api/v1/fleet/openframe/windows_profiles`. OpenFrame resolves the selected organizations to Fleet host IDs. Fleet applies a profile only to the same-tenant Windows hosts assigned to it, and only while they are enrolled in Windows MDM. An empty selection applies to zero devices. A newly enrolled host receives a profile after OpenFrame updates the recipient list.

Windows MDM discovery accepts numeric dotted client versions from 4.0 onward, including the 9.0 sent by Windows 11 25H2. Fleet still returns its supported enrollment version 4.0. [Upstream compatibility fix](https://github.com/fleetdm/fleet/releases/tag/fleet-v4.89.1)

| Method and suffix | Request | Response |
|---|---|---|
| `POST /` | `{profile_uuid?, name, syncml, host_ids}` | `{profile_uuid, name}` |
| `GET /` | | `{profiles: [{profile_uuid, name}]}` |
| `POST /enrolled_host_count` | `{host_ids, include_host_ids?}` | `{count, host_ids?}` |
| `GET /{profile_uuid}` | | `{profile_uuid, name, syncml}` |
| `PUT /{profile_uuid}/hosts` | `{host_ids, assignment_generation?}`, full replacement | `204` |
| `GET /{profile_uuid}/status` | | `{hosts: [{host_id, host_uuid, status, detail}]}` |
| `POST /{profile_uuid}/hosts/{host_id}/resend` | | `204` |
| `DELETE /{profile_uuid}` | | `204` |

Fleet claims the UUID and creates the definition and initial recipients in one transaction. Callers may supply a UUID to recover a timed-out create. Fleet returns the canonical value with a `w` prefix. A duplicate create returns `409` even after the profile and its removal data are deleted. The UUID claim persists after deletion, while a failed transaction releases the UUID for a retry. Unknown and foreign profile or resend host IDs return `404`. Recipient writes discard host IDs outside the tenant and IDs belonging to another platform. The create endpoint accepts user SyncML Add and Replace commands, including an optional Atomic wrapper. BitLocker settings are excluded, and label targeting, Fleet variables and OS update placement remain Premium.

The assignment generation is a nonnegative 64-bit integer. Fleet saves the latest generation on the profile in the same transaction as the recipients. An older request returns `409`; replaying the latest positive generation returns `204` and leaves the assignment intact. An omitted or zero generation works until the profile accepts a positive generation. Apply the Fleet assignment-generation migration before OpenFrame starts sending versioned updates.

Statuses are `pending`, `verifying`, `verified` or `failed`. Fleet returns failure details and accepts resend only from `failed` (`409` otherwise). The status table `host_mdm_windows_profiles` carries nullable `team_id` and `host_id` columns for CDC alongside `host_uuid`, `profile_uuid`, `status`, `detail`, `command_uuid` and `operation_type`. The migration attributes provably owned historical rows using the profile and a unique Windows host. Ambiguous historical rows retain null ownership.

The read-only enrolled-host count applies the same eligibility rules as profile status to the supplied IDs. It counts each eligible ID once and returns zero for an empty selection. Set `include_host_ids` to true to return the unique eligible IDs in ascending order, including an empty array when none are eligible. Without the option the response contains the count alone.

Deleting profiles and removing host assignments cancels pending installations. Reconciliation removes settings from previously targeted hosts and preserves settings shared by another profile still assigned to the host. A host deletion or team transfer drops the old assignments and queued profile delivery. Outside shared mode, Fleet keeps its upstream Windows profile targeting rules.

For a failed delivery in shared mode, Fleet lists refused settings before other results. The reply retains every reported setting and its Windows response code. The upstream result order is preserved outside shared mode.
