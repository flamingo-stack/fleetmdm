# Agent: verify the server certificate in openframe mode

**Slug:** `OPENFRAME(agent-verify-server-tls)` · **Files:**
[`orbit/cmd/orbit/orbit.go`](../../orbit/cmd/orbit/orbit.go) (`orbitAction`),
[`orbit/cmd/orbit/tls_openframe.go`](../../orbit/cmd/orbit/tls_openframe.go),
[`tls_openframe_windows.go`](../../orbit/cmd/orbit/tls_openframe_windows.go),
[`tls_openframe_darwin.go`](../../orbit/cmd/orbit/tls_openframe_darwin.go),
[`tls_openframe_stub.go`](../../orbit/cmd/orbit/tls_openframe_stub.go),
[`orbit/cmd/orbit/openframe_certs.pem`](../../orbit/cmd/orbit/openframe_certs.pem),
[`openframe/scripts/check-ca-bundle.sh`](../scripts/check-ca-bundle.sh),
[`openframe/scripts/update-ca-bundle.sh`](../scripts/update-ca-bundle.sh),
[`.github/workflows/ca-bundle.yml`](../../.github/workflows/ca-bundle.yml)

In openframe mode orbit verifies the server's TLS certificate even when its launch
arguments still carry `--insecure`, and it gives osqueryd a CA bundle so osqueryd can
verify the server too. The bundle holds the embedded Mozilla roots plus the roots the
OS trusts, so osqueryd trusts what orbit and the OpenFrame client already trust.
Upstream mode is unchanged.

## Why the fork carries this

The OpenFrame client starts orbit with the launch arguments it received when the tool
was installed. Until openframe-oss-lib dropped it, those arguments included
`--insecure`, which sets `InsecureSkipVerify` on every orbit client and also allows
plain HTTP. The arguments are stored on the device and only a forced reinstall
rewrites them, so removing the flag on the backend does not reach installed devices.
A new orbit binary does: the client updates it like any tool version.

osqueryd has its own TLS stack. Upstream gives it a CA file either through the
installer (`certs.pem` from `orbit/pkg/packaging`) or through `--fleet-certificate`.
OpenFrame installs orbit without the installer, so orbit writes the bundle itself.

## What changed

- `dropOpenframeInsecure` runs in `orbitAction` before the first read of `insecure`.
  In openframe mode, when `--insecure` or `ORBIT_INSECURE` is set, it logs a warning
  and sets the flag to false, so every later `c.Bool("insecure")` sees false. With
  `ORBIT_OPENFRAME_ALLOW_INSECURE=true` in orbit's environment the flag is kept, for
  development only.
- In the openframe branch of the osqueryd setup orbit passes
  `--tls_server_certs <path>`: the `--fleet-certificate` file when set, otherwise
  `certs.pem`, which it writes to the root dir on every start: the embedded bundle,
  then every root the OS trusts for TLS servers that the bundle lacks (see below).
  A failed write is logged as a warning and orbit still passes the path, so a bundle
  written by an earlier start keeps working and orbit itself keeps running.
- `openframe_certs.pem` is a byte copy of `orbit/pkg/packaging/certs.pem`. Importing
  `orbit/pkg/packaging` would pull the installer builders into the agent (+6.4 MB on
  Windows). `TestOpenframeOsqueryCertsMatchPackaging` fails when the two differ.

## Keeping the bundle current

Once osqueryd verifies the server, an expired or removed root in this bundle, or a
server chain that moves to a root the bundle lacks, stops osqueryd from checking in
while orbit keeps working. The bundle only changes when someone refreshes it, so:

- **Check.** `openframe/scripts/check-ca-bundle.sh` compares the bundle with curl's
  extract of Mozilla's root store (`https://curl.se/ca/cacert.pem`). It fails when the
  two copies differ, when the bundle holds no certificates, when a root has expired, or
  when Mozilla no longer carries a root (exit 1). Roots Mozilla added that the bundle
  lacks are listed but do not fail it. When curl.se cannot be reached it fails with exit 2
  and says so: re-run it once curl.se answers. The
  `CA Bundle` workflow runs it daily, on pull requests that touch the bundle or the
  scripts, and in `release.yml` before the client is built: a release that ships orbit
  does not run while the check fails.
- **Refresh.** `openframe/scripts/update-ca-bundle.sh` takes upstream Fleet's
  `orbit/pkg/cabundle/certs.pem`, which upstream's nightly `update-certs` workflow
  rebuilds from Mozilla's data, writes both copies and runs the check. Pass an upstream
  commit to pin it. Commit the two files in a pull request.
- **Who and when.** Whoever owns the fork's release runs the refresh when the daily
  `CA Bundle` run fails (GitHub notifies the person who last changed the workflow's
  schedule) or a release stops on it, and before any release that is meant to change
  what osqueryd trusts.
- **After the next upstream sync.** Upstream moved the bundle to `orbit/pkg/cabundle`
  (fleetdm/fleet#56317) and refreshes it nightly. `orbit/pkg/packaging/certs.pem` then
  disappears and `TestOpenframeOsqueryCertsMatchPackaging` fails. Embed upstream's
  `cabundle` bundle as the base that `openframeOsqueryCertPath` appends the OS roots to,
  and drop `openframe_certs.pem`, `update-ca-bundle.sh` and the copy check; keep
  `check-ca-bundle.sh` pointed at the new path. Orbit's own writer of `certs.pem` stays.
  Upstream's writer runs only in the plain-Fleet branch of `orbitAction`; it must stay
  out of openframe mode after the sync, or it would rewrite `certs.pem` without the OS
  roots.

## Roots the OS trusts

Orbit and the OpenFrame client verify the server with the OS trust store. osqueryd
uses OpenSSL with the file it is given, so on its own it would refuse a server whose
chain ends in a root that only the OS trusts: a TLS-inspecting proxy or antivirus
installs exactly such a root. Orbit therefore adds those roots to `certs.pem`:

- **Candidates.** Windows: every certificate in the `ROOT` system store (local
  machine, group policy and enterprise roots). macOS: every certificate in
  `/Library/Keychains/System.keychain`, where admin- and MDM-installed roots live,
  read with `security find-certificate -a -p`. Apple's built-in roots are not read;
  the embedded Mozilla bundle covers the public ones. Other platforms add nothing.
- **Filter.** A candidate is added only when it is a self-signed CA and the OS itself
  trusts it for TLS servers. Self-signed is OpenSSL's test: subject equal to issuer, the
  authority key id (when present) equal to the subject key id, and a CA (or a v1
  certificate). The self-signature is not checked, as OpenSSL does not check it on a
  trust anchor, so SHA-1 roots count. Leaf certificates the System keychain or the ROOT
  store also hold (Wi-Fi, device identity, self-signed `localhost` certificates) are
  left out. Trust, Windows: `x509.Certificate.Verify` with no roots and the server-auth
  usage runs CryptoAPI, so the OS's distrust and usage restrictions apply; an expired
  root, a code-signing-only root or one the OS does not trust is left out. Trust, macOS:
  the admin trust settings (`security trust-settings-export -d`), where the trust an admin
  or an MDM profile gives a certificate is stored. A root is kept when its settings are
  an empty list or missing (trusted for everything; `security add-trusted-cert -d`
  without a policy stores it with no list at all) or the first entry that applies to SSL says
  "trust as root"; entries for another policy (S/MIME, code signing), one host name or
  one application do not apply, a deny drops the root, and a root with no admin trust
  entry or outside its validity dates is left out. This is how Go's `crypto/x509` read
  them before Go 1.18. `Verify` is not used on macOS: the Security framework applies its
  server-certificate rules (at most 825 days of validity, a server-auth usage entry) to
  the root as if it were the server certificate, and rejects all 158 of Apple's own
  built-in roots (measured on macOS 27), so it would drop every real company root. On
  macOS 26.6.2 a root set to Always Trust in Keychain Access and a root installed by a
  configuration profile were both kept.
- The `CA Bundle` check covers the embedded bundle only, not the roots each device
  adds. On Windows those include roots Mozilla dropped that Windows still trusts (such
  as DigiCert Global Root CA), so osqueryd trusts what orbit trusts.
- Roots already in the embedded bundle are not repeated. When the OS store cannot be
  read, orbit logs a warning and writes the embedded bundle only. When it adds roots
  it logs how many.

The roots are re-read on every orbit start, so a root installed or removed later is
picked up at the next start.

## Self-signed servers (local k3d, self-hosted)

A server with a certificate from a private CA needs `--fleet-certificate <CA file>`
in the launch arguments (openframe-oss-lib `openframe.management.agent-extra-run-args`).
It covers both orbit and osqueryd. `ORBIT_OPENFRAME_ALLOW_INSECURE` affects orbit only,
not osqueryd.

## Tests

`orbit/cmd/orbit/tls_openframe_test.go`: the flag and environment combinations of
`dropOpenframeInsecure`, the certificate path choice and file write (OS roots
appended after the embedded bundle, an unreadable OS store, a failed write),
`appendMissingRoots` (no duplicates, a missing final newline), `isSelfSignedCA` (a leaf,
a self-signed non-CA, a same-named intermediate, every Mozilla root), a root no trust
store holds being left out, the real OS store on the test machine (Windows: at least one
trusted root, each one verifying; every platform: only self-signed CAs), the bundle copy check, and `TestOrbitActionUsesOpenframeTLSHelpers`, which parses `orbit.go` and fails
when `orbitAction` reads `--insecure` before `dropOpenframeInsecure` runs or stops
passing the bundle path to osqueryd. `tls_openframe_darwin_test.go`: parsing the
`security` output (non-certificate and broken blocks are skipped); the trust settings
decision (an empty list, SSL trust, deny, unspecified, S/MIME only, entry order, host name
and application limits, an entry with no trust settings list, a list that is not a list,
a root with no entry, validity dates, a 20-year root with no usage entry);
a broken or empty export; and exporting the admin trust settings of the test Mac.
