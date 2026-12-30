# Mac enrollment per tenant (OpenFrame)

A Mac (iPhone, iPad) enrolls into Fleet Free with upstream's enrollment page and OTA profile, without Apple Business
Manager: the user opens `/enroll?enroll_secret=...`, downloads the profile and approves it once. Upstream builds every
address of that flow from one server URL. In shared mode each tenant has its own public address, and OpenFrame has to
know which Macs are enrolled. All changes apply only in shared mode; otherwise everything is upstream's.

Turning Apple MDM on is upstream's: it needs the instance's APNs certificate.

## The tenant's address

The enroll secret names the tenant, and the tenant's `mdm.windows_server_url` is its public MDM address, for Apple
devices too (`openframeTenantAppleMDMAddress`, `server/service/openframe_macos_enrollment.go`). The address may have a path that a
proxy in front of Fleet takes off, e.g. `https://tenant.example.com/mdm`:

| URL | Built from | With that address |
|---|---|---|
| links of the enrollment page | the path of the address | `/mdm/api/v1/fleet/enrollment_profiles/ota` |
| OTA callback in the OTA profile | the address | `https://tenant.example.com/mdm/api/v1/fleet/ota_enrollment` |
| MDM and SCEP URLs in the SCEP payload, the enrollment profile and its renewal | the address without a trailing `/mdm` | `https://tenant.example.com/mdm/apple/mdm`, `.../mdm/apple/scep` |

Fleet's own Apple paths start with `/mdm/apple/`, so the proxy has to pass those unchanged.

- An unknown secret is refused (403) when the profile is downloaded. Upstream refuses it at the callback.
- A tenant without an address can't enroll Apple devices: the profile is refused (400), and no host is created.
- The page itself renders for any secret, as upstream; the refusal comes with the download.
- **Certificate renewal** (`RenewSCEPCertificates`) sends each device a profile with the address of the tenant it enrolled
  into (`nano_devices.enroll_team_id`), not the instance's. It is the tenant's address at the time of the renewal. A
  tenant that fails doesn't stop the others or the rest of the run: it is logged as an error and tried again by the next
  run. A device without a recorded tenant isn't renewed; that is logged as an error too.

The secret in the link enrolls devices into the tenant, so the link is as sensitive as the secret. A link can't move
a device that another tenant has (409, see "Enrollment" in
[mysql-multitenancy-feature.md](mysql-multitenancy-feature.md)).

Not changed, still on the instance's address: Apple Business Manager and account-driven enrollment, and the renewal of
their profiles and of ACME certificates.

## The Mac's MDM state

`openframe_host_mdm` ([windows-host-mdm.md](windows-host-mdm.md)) gets a row for every Mac too
(`server/datastore/mysql/openframe_macos_enrollment.go`):

| Column | Written |
|---|---|
| `team_id` | with every write below, and when the host moves to another team |
| `mdm_enrolled`, `mdm_name` | copied from `host_mdm` when the Mac enrolls, when its enrollment ends (the profile is removed, or an admin turns MDM off) and after the `mdm` detail query; `mdm_name` is `Fleet` for this Fleet, empty when not enrolled |
| `last_mdm_checkin_at` | when the Mac asks for a command or answers one, at most once every 15 minutes, and only in the tenant the device enrolled into |

- The detail query writes only while Apple MDM is on (`mdm.enabled_and_configured`).
- On enrollment the name is `Fleet` at once: upstream leaves `host_mdm.mdm_id` as the Mac last reported it until the next
  detail refresh.
- A write that changes nothing leaves `updated_at` alone, so it adds no binlog event.
- A failed check-in record is logged and doesn't fail the check-in. The two others fail with the operation they belong to.
- There is no migration: Macs get their rows as they report.
- The Windows columns stay NULL. iPhones and iPads get no row.

## Profiles stay in the tenant

Upstream's profile and declaration schedule, and the first profiles after an enrollment, find the hosts of a device by its
hardware uuid. The agent reports the uuid, so a host of another tenant can have the same one, and its tenant's profiles
would go to the device: the fleetd configuration with that tenant's enroll secret among them. In shared mode both queries
(`openframeAppleReconcileHostsStmt`) skip a host unless:

- the device enrolled into the host's team (`nano_devices.enroll_team_id`), and
- no other host, of any team, has the uuid.

The first condition is recorded before the first profiles are sent. A skipped device keeps the profiles it has and gets no
new ones until the other host is deleted.

## Not verified on a real Mac yet

The whole enrollment, the renewal of its certificate, and the removal of the profile.

## Tests

- `server/service/openframe_macos_enrollment_test.go`
- `server/service/osquery_utils/openframe_macos_enrollment_test.go`
- `server/datastore/mysql/openframe_macos_enrollment_test.go` (`MYSQL_TEST=1`)
