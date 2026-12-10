# Agent: verify the server certificate in openframe mode

**Slug:** `OPENFRAME(agent-verify-server-tls)` · **Files:**
[`orbit/cmd/orbit/orbit.go`](../../orbit/cmd/orbit/orbit.go) (`orbitAction`),
[`orbit/cmd/orbit/tls_openframe.go`](../../orbit/cmd/orbit/tls_openframe.go),
[`orbit/cmd/orbit/openframe_certs.pem`](../../orbit/cmd/orbit/openframe_certs.pem),
[`openframe/scripts/check-ca-bundle.sh`](../scripts/check-ca-bundle.sh),
[`openframe/scripts/update-ca-bundle.sh`](../scripts/update-ca-bundle.sh),
[`.github/workflows/ca-bundle.yml`](../../.github/workflows/ca-bundle.yml)

In openframe mode orbit verifies the server's TLS certificate even when its launch
arguments still carry `--insecure`, and it gives osqueryd a CA bundle so osqueryd can
verify the server too. Upstream mode is unchanged.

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
  `certs.pem`, which it writes from the embedded bundle to the root dir on every start.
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
  disappears and `TestOpenframeOsqueryCertsMatchPackaging` fails. Switch orbit to the
  embedded `cabundle` bundle, so orbit has one writer of `certs.pem`, and drop
  `openframe_certs.pem`, `update-ca-bundle.sh` and the copy check; keep
  `check-ca-bundle.sh` pointed at the new path.

## Self-signed servers (local k3d, self-hosted)

A server with a certificate from a private CA needs `--fleet-certificate <CA file>`
in the launch arguments (openframe-oss-lib `openframe.management.agent-extra-run-args`).
It covers both orbit and osqueryd. `ORBIT_OPENFRAME_ALLOW_INSECURE` affects orbit only,
not osqueryd.

## Tests

`orbit/cmd/orbit/tls_openframe_test.go`: the flag and environment combinations of
`dropOpenframeInsecure`, the certificate path choice and file write, the bundle copy
check, and `TestOrbitActionUsesOpenframeTLSHelpers`, which parses `orbit.go` and fails
when `orbitAction` reads `--insecure` before `dropOpenframeInsecure` runs or stops
passing the bundle path to osqueryd.
