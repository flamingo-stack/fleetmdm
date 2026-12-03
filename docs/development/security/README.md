
# Security

This document describes the security model, patterns, and review guidelines that apply to the FleetMDM repository at [flamingo-stack/fleetmdm](https://github.com/flamingo-stack/fleetmdm). FleetMDM is Flamingo's fork of the open-source Fleet device management platform, extended for the OpenFrame multitenant MSP ecosystem. Because the fork tracks an upstream project and adds a tenancy layer on top of it, security here has two faces: the security properties Fleet already provides for managing a fleet of devices (MDM, osquery, authentication, RBAC), and the OpenFrame-specific hardening added on top (tenant isolation, bearer-token agent auth, KMS-wrapped keys).

> This is a documentation guide, not a vulnerability-disclosure channel. The project does not use GitHub Issues or GitHub Discussions; security and support conversations happen in the OpenMSP Slack community (https://www.openmsp.ai/, invite: https://join.slack.com/t/openmsp/shared_invite/zt-36bl7mx0h-3~U2nFH6nqHqoTPXMaHEHA).

## Table Of Contents

- [Architecture Context](#architecture-context)
- [Authentication And Authorization Patterns](#authentication-and-authorization-patterns)
- [Data Encryption And Secure Storage](#data-encryption-and-secure-storage)
- [Input Validation And Sanitization](#input-validation-and-sanitization)
- [Common Security Vulnerabilities And Mitigations](#common-security-vulnerabilities-and-mitigations)
- [Security Testing And Code Review Guidelines](#security-testing-and-code-review-guidelines)
- [Environment Variables And Secrets Management](#environment-variables-and-secrets-management)
- [Endpoint And Fleet-Owned Device Hardening](#endpoint-and-fleet-owned-device-hardening)

## Architecture Context

FleetMDM is published and consumed as a **service**: the organization's code graph records no upstream dependencies and no downstream consumers for this repository, and coverage is reported as **partial** — an empty consumer list here does not prove nothing else in the organization integrates with it, only that no fresh snapshot currently records such an edge.

The server (`cmd/fleet`) exposes a REST API consumed by the `orbit`/`fleetd` agents, the React/TypeScript web console in `frontend/`, and the `fleetctl` CLI. It persists to MySQL, coordinates live queries and caching through Redis, and streams inventory/compliance events toward Kafka and Pinot for OpenFrame analytics. Security-relevant request flow runs:

```mermaid
flowchart TD
    Agent["fleetd / orbit agent"]
    Chrome["Chrome extension (fleetd-chrome)"]
    Console["Web console (frontend/)"]
    CLI["fleetctl CLI"]
    API["Fleet Server API (cmd/fleet)"]
    Auth["OpenFrame Auth Manager"]
    MySQL["MySQL datastore"]
    Redis["Redis cache / live-query pub-sub"]
    KMS["Cloud KMS (server private key)"]

    Agent --> API
    Chrome --> API
    Console --> API
    CLI --> API
    API --> Auth
    Auth --> KMS
    API --> MySQL
    API --> Redis
```

Deeper architecture, component responsibilities, and the full data-flow sequence are covered in `../architecture/README.md` and `../../reference/architecture/overview.md`; the full ecosystem/dependency picture is in `../../reference/architecture/ecosystem.md`. This document focuses on the security-relevant subset of that architecture.

## Authentication And Authorization Patterns

### Session And User Authentication

Fleet's server authenticates human operators (session-based login, SSO) and machine identities (hosts/agents, API tokens) through distinct paths that converge on the same `server/service` layer referenced in `docs/reference/architecture/overview.md`. When adding or modifying authentication-adjacent code under `server/`, `cmd/`, or `ee/server/`, keep in mind the active repository rules:

- **FLEETMDM-004** requires all server-side logging to go through `*slog.Logger` using the context-aware methods (`InfoContext`, `ErrorContext`, `DebugContext`) with structured key-value pairs — never string-interpolated values. This matters for auth code specifically because interpolating a token, password, or session ID into a log message is both a logging-rule violation and a credential-leak risk.
- **FLEETMDM-002** requires errors inside `cmd/`, `server/`, and `ee/server/` to be created with `ctxerr.New`/`ctxerr.Wrap` (from `server/contexts/ctxerr`) rather than bare `fmt.Errorf`/`errors.New`, so that authorization failures are routed through centralized observability instead of silently dropped.
- **FLEETMDM-006** requires enterprise-only behavior (including EE-only auth flows) to be injected through `EnterpriseOverrides` function fields set via `SetEnterpriseOverrides`, never by importing `ee/server/service` directly from `server/service` or type-asserting `Service` to an EE type. This keeps the authorization boundary between OSS and EE features explicit and testable.

### Certificate-Authority And MDM Credential Validation

`ee/server/service/certificate_authorities.go` is a concrete, inlined example of the authorization and validation pattern used across the service layer. Every exported method begins with an explicit authorization check before touching any data:

```go
func (svc *Service) GetCertificateAuthority(ctx context.Context, id uint) (*fleet.CertificateAuthority, error) {
	if err := svc.authz.Authorize(ctx, &fleet.CertificateAuthority{}, fleet.ActionRead); err != nil {
		return nil, err
	}
	// ...
}
```

The same file enforces least-privilege at the type level: `NewCertificateAuthority` requires `fleet.ActionWrite`, `ListCertificateAuthorities` requires `fleet.ActionList`, and callers must supply exactly one certificate-authority payload (DigiCert, Hydrant, custom EST, NDES SCEP, custom SCEP, or Smallstep) — never zero, never more than one — enforced in `validatePayload`. Secrets such as `APIToken`, `ClientSecret`, and SCEP `Password`/`Challenge` are validated against `fleet.MaskedPassword` so that a round-tripped masked value from the UI is rejected rather than accidentally persisted as the literal mask string.

### OpenFrame Multitenancy Layer

The fork adds `server/service/openframe/openframe_authorization_manager.go`, which defines `OpenFrameAuthorizationManager`, the multitenancy auth manager referenced from the agent/client code (`client/orbit_client.go` carries the OpenFrame bearer-token `authManager`/`machineIdProvider` fields). Related OpenFrame-specific identity logic lives in `client/orbit_identifier_openframe.go` (identity-move handling) and `client/orbit_reenroll_openframe.go` (401-streak-persistence logic that drives re-enrollment when a device's bearer token is rejected repeatedly).

Because this logic lives inside files that originate from upstream `fleetdm/fleet`, **rule FLEETMDM-001** applies: any edit to a shared upstream file must be wrapped in sentinel comments —

```go
// >>> OPENFRAME(<slug>): <why> — openframe/docs/<doc>.md
... fork-specific logic ...
// <<< OPENFRAME(<slug>)
```

— so that upstream syncs can locate, preserve, and reapply the fork's tenancy and auth logic. Net-new fork-only code under paths like `server/service/openframe/` is exempt from this sentinel requirement since there is no upstream version to reconcile against.

### Windows MDM Per-Tenant Identity

`cmd/fleet/openframe_windows_wstep.go` guards shared-mode boot so that each OpenFrame tenant gets its own Windows MDM WSTEP certificate pair, preventing one tenant's Windows devices from being issued certificates under another tenant's identity.

## Data Encryption And Secure Storage

### Server Private Key Wrapping With Cloud KMS

`cmd/fleet/openframe_private_key_kms.go` implements `openframeServerPrivateKeyFromKMS`, which wraps the Fleet server's private key using Google Cloud KMS rather than storing it as a bare config value. The server private key is a high-value secret: it is used to sign/encrypt MDM-related material, and `ee/server/service/certificate_authorities.go#validatePayload` explicitly refuses to create any certificate authority unless `svc.config.Server.PrivateKey` is configured, pointing operators to `https://fleetdm.com/learn-more-about/fleet-server-private-key` for background.

This file is subject to the same OpenFrame-fork rules as other server code:
- **FLEETMDM-001** (sentinel comments for upstream-originated changes),
- **FLEETMDM-006-2** (cron/schedule error handling must use the local `errHandler(ctx, logger, msg, err)` helper for non-fatal errors, reserving direct `fmt.Errorf`-wrapped returns for fatal errors that should abort the job), and
- **FLEETMDM-007-2** (each distinct processing phase in a cron-style job must open its own OpenTelemetry span via `tracer.Start(ctx, "<subsystem>.<phase>")` with `span.RecordError(err)` on failure and phase timing logged through `logger.InfoContext`).

### Credential Fields At Rest

Certificate-authority secrets (API tokens, client secrets, SCEP challenges/passwords) are modeled as dedicated struct fields (`APIToken`, `ClientSecret`, `Password`, `Challenge`) rather than generic maps, which keeps them out of generic logging/serialization paths and lets `fleet.MaskedPassword` comparisons guard against accidental overwrite-with-mask bugs. When adding a new certificate-authority type, mirror this pattern: a typed payload struct, a `Preprocess()` step, and a dedicated `validateX` function that checks URL scheme, required non-empty fields, and masked-password handling before the CA is persisted via `svc.ds.NewCertificateAuthority`.

### Disk Encryption On Managed Endpoints

For Fleet-owned company devices (not customer-managed fleets), `handbook/it/security.md` documents the baseline: FileVault full-disk encryption is required on macOS devices provisioned through Apple's DEP, with recovery keys escrowed so a lost laptop is "a minor inconvenience and not an incident." The same document also mandates Gatekeeper (code-signing enforcement), host firewall with stealth mode, and firewall logging — all configured through CIS Benchmark for macOS 12-derived configuration profiles.

### TLS Configuration

For self-signed or private-CA Fleet deployments, `tools/fleet-mcp/.env.example` documents the supported TLS options for the Fleet MCP server's connection back to a Fleet instance — pick at most one:

```bash
# Option A: Skip TLS verification — DEV/TEST ONLY, never use in production.
# FLEET_TLS_SKIP_VERIFY=true

# Option B: Trust a custom CA certificate (recommended for self-signed Fleet).
# FLEET_CA_FILE=/path/to/ca.pem
```

`FLEET_TLS_SKIP_VERIFY` disables certificate validation entirely and must never be set outside local development or isolated test environments; the server itself logs an error if `FLEET_BASE_URL` is not a localhost address when this flag is set, as a guard rail against accidental production use.

## Input Validation And Sanitization

### Server-Side osquery Input Validation

Several maintained-apps validators under `cmd/maintained-apps/validate/` build raw `osqueryi --json` queries by string concatenation, which makes input validation mandatory before any value reaches the query. The shared guard is `validateSqlInput` (`cmd/maintained-apps/validate/main.go`):

```go
func validateSqlInput(input string) error {
	// Allow alphanumeric, spaces, dots, hyphens, underscores, forward/back slashes, colons, parentheses, pluses.
	if matched, _ := regexp.MatchString(`^[a-zA-Z0-9\s.\-_/\\:()+,&]*$`, input); !matched {
		return fmt.Errorf("invalid characters in input: %s", input)
	}
	return nil
}
```

Both `cmd/maintained-apps/validate/darwin.go#appExists` and `cmd/maintained-apps/validate/windows.go#appExists` call this validator on every externally-influenced value (`appName`, `uniqueAppIdentifier`, `appPath`, `uniqueIdentifier`) before interpolating it into a `SELECT ... WHERE ... LIKE '%value%'` query string, and refuse to execute the query if validation fails. When adding a new call site that builds an osquery string from external input, the same allow-list validation must happen first — do not assume an identifier sourced from a manifest file is automatically safe.

### Certificate-Authority Field Validation

`ee/server/service/certificate_authorities.go` layers multiple validation stages for every CA payload before persistence:

- `validateCAName` enforces a reserved-word check (the literal name `NDES` is rejected because it is reserved for the built-in NDES SCEP proxy), a non-empty / ≤255-character length check, and an alphanumeric-plus-underscore character check via `isAlphanumeric` (`^\w+$`).
- `validateURL` requires the URL to parse via `url.ParseRequestURI` and restricts the scheme to `https` or `http`.
- `validateDigicertCACN`, `validateDigicertSeatID`, and `validateDigicertUserPrincipalNames` each scan the field for `FLEET_VAR_*` template variables via `variables.Find` and only allow an explicit allow-list (`FleetVarHostEndUserEmailIDP`, `FleetVarHostHardwareSerial`, `FleetVarHostPlatform`) — any other Fleet variable reference is rejected with a descriptive error naming the offending variable.
- Custom SCEP proxy challenges are checked against `printableStringChallengeRegexp` (`^[A-Za-z0-9'()+,./:=?-]*$`) because Windows encodes the SCEP challenge password as an ASN.1 `PrintableString`; a challenge containing characters like `_` would otherwise make Windows certificate enrollment fail with a non-printable-character error. This regular expression is kept in sync with the equivalent `PRINTABLE_STRING_REGEX` used in the frontend's `CustomSCEPForm` helpers, so a change on one side must be mirrored on the other.

### Frontend Input Hygiene

The frontend (`package.json`) depends on `dompurify` (sanitizing any HTML rendered from user- or server-supplied content, e.g. through `react-markdown`/`remark-gfm`) and `validator` for structured input validation (emails, URLs, and similar formats) in form components. Any new frontend surface that renders Markdown or HTML sourced from an API response should route it through the existing DOMPurify-based sanitization rather than introducing a second, ad hoc sanitizer.

### Script Execution Wrapping

`cmd/maintained-apps/validate/darwin.go#executeScript` and `cmd/maintained-apps/validate/windows.go#executeScript` write install/uninstall script contents to a temp file using `constant.DefaultFileMode` before executing, rather than piping untrusted script text directly into a shell invocation — this avoids shell-quoting injection issues that arise from passing script bodies as command-line arguments.

## Common Security Vulnerabilities And Mitigations

| Vulnerability Class | Where It Matters In FleetMDM | Mitigation In Place |
|---|---|---|
| SQL/query injection into osquery | `cmd/maintained-apps/validate/darwin.go`, `windows.go` building `osqueryi --json` queries by concatenation | `validateSqlInput` allow-list regex gate before every query is built |
| Credential leakage via logs | Any server-side logging of auth tokens, API keys, SCEP challenges | FLEETMDM-004 mandates structured `slog` key-value logging, not string interpolation, making it easier to redact or audit sensitive fields at the logging boundary |
| Masked-password round-trip bugs | Certificate-authority update flows (DigiCert API token, Hydrant client secret, SCEP password) | Explicit comparisons against `fleet.MaskedPassword` reject a client accidentally re-submitting the masked placeholder as a real secret |
| SSRF / malicious CA URLs | `validateURL` in `ee/server/service/certificate_authorities.go` | Scheme restricted to `http`/`https`; each CA type additionally live-validates the URL against the real service (`svc.digiCertService.VerifyProfileID`, `svc.estService.ValidateESTURL`, `svc.scepConfigService.ValidateSCEPURL`) before it is trusted |
| Template-variable abuse in CA fields | DigiCert CN / Seat ID / user-principal-name fields accepting `FLEET_VAR_*` | Only a fixed allow-list of `FleetVar*` identifiers is accepted; anything else is rejected by name in the error message |
| TLS downgrade in tooling | `tools/fleet-mcp/.env.example` `FLEET_TLS_SKIP_VERIFY` | Documented as dev/test only; server logs an error if used against a non-localhost `FLEET_BASE_URL` |
| Secrets committed to source or shell history | Any `.env` file, Slack/GitHub tokens, MCP auth tokens | `*_FILE` indirection pattern (see Environment Variables section) keeps the raw secret out of process environment and shell history |
| Fork drift silently dropping security fixes | Any OpenFrame-specific change to an upstream-originated Go/YAML file | FLEETMDM-001 sentinel comments make every fork delta discoverable and reconcilable on the next upstream sync |
| Swallowed or mis-scoped errors hiding auth failures | Service-layer and cron code under `server/`, `cmd/`, `ee/server/` | FLEETMDM-002 (ctxerr), FLEETMDM-002-2 (`fmt.Errorf("...: %w", err)` wrapping at call boundaries), and FLEETMDM-006-2 (errHandler for non-fatal cron errors) |

## Security Testing And Code Review Guidelines

### Active Review Rules

This repository enforces an active, machine-checked rule set (queried live rather than hand-maintained) over Go and YAML files. The rules most relevant to security-sensitive changes:

- **FLEETMDM-001** — *error severity.* Any edit to a file that originates from upstream `fleetdm/fleet` (matched against `**/*.go`, `**/*.yaml`, `**/*.tpl`) must wrap the change in `// >>> OPENFRAME(<slug>): <why>` / `// <<< OPENFRAME(<slug>)` sentinel comments. A pull request that modifies a shared upstream file without these sentinels is rejected.
- **FLEETMDM-002** — *error severity.* New errors inside `cmd/**/*.go`, `server/**/*.go`, `ee/server/**/*.go` must be created with `ctxerr.New(ctx, ...)` / `ctxerr.Wrap`, not bare `fmt.Errorf`/`errors.New`, except in leaf utility packages with no context access.
- **FLEETMDM-002-2** — *warn severity.* Every error returned from a called function must be wrapped with `fmt.Errorf("<context>: %w", err)` at the call boundary, across server, orbit, and tool packages alike.
- **FLEETMDM-004** — *error severity.* Server-side logging must use `*slog.Logger` with `InfoContext`/`ErrorContext`/`DebugContext` and structured key-value pairs, with the logger threaded through function signatures instead of accessed globally.
- **FLEETMDM-004-2** — *warn severity.* Components needing only a subset of `Service`'s capabilities must depend on a focused `<Domain>LookupService`/`<Domain>Service` sub-interface, not the monolithic `Service` interface.
- **FLEETMDM-006** — *error severity.* Enterprise-only behavior must be injected via `EnterpriseOverrides` function fields set through `SetEnterpriseOverrides`; direct imports of `ee/server/service` from `server/service`, or type-asserting `Service` to an EE type, are rejected.
- **FLEETMDM-006-2** — *warn severity.* Cron/schedule jobs (`cmd/fleet/cron.go` and sibling files) must use the local `errHandler(ctx, logger, msg, err)` helper for non-fatal errors and return fatal errors directly, wrapped; `log.Fatal`, `panic`, and bare `fmt.Println` are disallowed for error reporting in new cron jobs.
- **FLEETMDM-007-2** — *info severity.* Each distinct phase of a long-running cron function must open its own span via `tracer.Start(ctx, "<subsystem>.<phase>")`, record errors on the span with `span.RecordError(err)`, and log phase timing with `logger.InfoContext`.

Before changing code under `cmd/`, `server/`, or `ee/server/`, confirm the currently active rule set for the files you are touching — the rule catalog is enforced per-file-glob and can evolve independently of this document.

### What To Check In A Security-Relevant Review

1. **Authorization first.** Every new service method that reads or mutates state should open with an `svc.authz.Authorize(ctx, &fleet.X{}, fleet.ActionY)` call, matching the pattern in `ee/server/service/certificate_authorities.go`, before any datastore access.
2. **No bypass of masked-password checks.** Any new secret field on a certificate authority, integration, or similar config object should be checked against `fleet.MaskedPassword` on update paths, mirroring the DigiCert/Hydrant/EST/SCEP handling.
3. **Allow-list, not deny-list, validation.** New string fields that end up in a query, shell command, or template should be checked with an explicit allow-list regex (as `validateSqlInput` and `printableStringChallengeRegexp` do) rather than a deny-list of "known bad" characters.
4. **No raw secrets in logs or error messages.** Error strings constructed with `ctxerr`/`fmt.Errorf` wrapping should name the operation that failed, not echo the secret value itself.
5. **EE/OSS boundary respected.** A reviewer should reject any PR that has `server/service` importing `ee/server/service` directly, per FLEETMDM-006.
6. **Fork-sentinel presence.** When a diff touches a file under `server/`, `cmd/`, or similar upstream-originated paths, confirm the OpenFrame sentinel comments are present and name a real doc slug, per FLEETMDM-001.

### Automated And Manual Testing Surfaces

- `cmd/cpe/validate/main.go` and `cmd/cve/validate/main.go` validate the integrity of vulnerability-feed data (CPE translations, MacOffice release notes, MSRC bulletins, NVD JSON dictionaries, goval-dictionary SQLite databases) before they are shipped — these act as a data-integrity test gate for the vulnerability-scanning pipeline described in `../../reference/architecture/overview.md`.
- `cmd/maintained-apps/validate/main.go` runs an end-to-end install/verify/uninstall cycle against real macOS/Windows hosts for every maintained-app manifest, confirming SHA256 hashes match (`maintainedApp.SHA256`), that `osqueryi` subsequently reports the installed app/version, and that uninstall actually removes it — a practical defense against shipping a tampered or stale installer reference.
- Broader test conventions, fixtures, and how to run the Go/TypeScript test suites are covered in `../testing/README.md`.

## Environment Variables And Secrets Management

### `.env`-File Pattern And `_FILE` Indirection

Two example environment files in this repository show the expected secrets-handling pattern for auxiliary services, and both favor an **indirection option**: read the secret from a file path rather than directly from the environment, so the raw value never appears in `ps`, shell history, or a long-lived config file.

`tools/fleet-mcp/.env.example`:

```bash
# Bearer token MCP clients must send in the Authorization header.
# Required at startup on every transport, including stdio. The server refuses
# to start without it. Generate with:
#   openssl rand -hex 32
MCP_AUTH_TOKEN=YOUR_MCP_AUTH_TOKEN

# Alternative: read MCP_AUTH_TOKEN from a file. When set, MCP_AUTH_TOKEN_FILE
# wins over MCP_AUTH_TOKEN. Useful for systemd LoadCredential, Docker secrets,
# or any setup where the token should not appear in process env.
# MCP_AUTH_TOKEN_FILE=/run/secrets/mcp_auth_token

# Fleet API token — generate one in Fleet under Settings > Integrations > API.
FLEET_API_KEY=YOUR_FLEET_API_KEY

# Alternative: read FLEET_API_KEY from a file. When set, FLEET_API_KEY_FILE
# wins over FLEET_API_KEY. Recommended for production deployments to keep the
# admin Fleet token out of env (where it lands in `ps`, shell history, and
# claude_desktop_config.json which is readable by your UID).
# FLEET_API_KEY_FILE=/run/secrets/fleet_api_key
```

The comments in this file are explicit about *why* the `_FILE` variant exists: it is meant for systemd `LoadCredential`, Docker secrets, or any deployment where the admin Fleet API token should never land in process environment, shell history, or a JSON config file readable by the local user. When wiring a new secret into any tool in this repository, prefer adding both a plain `VAR` and a `VAR_FILE` variant following this existing convention, with the file variant taking precedence when both are set.

`tools/fleet-slackbot/.env.example` documents the secrets needed for the Slack/GitHub/Anthropic integration used by the Slack bot tooling:

```bash
# Slack
SLACK_BOT_TOKEN=xoxb-your-bot-token
SLACK_APP_TOKEN=xapp-your-app-level-token

# GitHub
GITHUB_TOKEN=ghp_your_github_token

# Anthropic
ANTHROPIC_API_KEY=sk-ant-your-key

# Webhook
GITHUB_WEBHOOK_SECRET=your-webhook-secret

# Fleet MCP Server
FLEET_MCP_AUTH_TOKEN=YOUR_MCP_AUTH_TOKEN
```

None of these example values are real credentials — every `.env.example` file in this repository is a template to copy (`cp .env.example .env`) and fill in locally; never commit the resulting `.env` file.

### Sails-Based Apps (`ee/fleet-agent-downloader`, `ee/vulnerability-dashboard`)

Both Sails.js apps under `ee/` ship a `config/security.js` that enables CSRF protection by default:

```javascript
module.exports.security = {
  csrf: true
};
```

and a `config/session.js` with a placeholder session secret that documents the production risk explicitly:

```javascript
module.exports.session = {
  // Session secret is automatically generated when your new app is created.
  // Replace at your own risk in production-- you will invalidate the cookies
  // of your users, forcing them to log in again.
  secret: 'DUMMY_SECRET_REPLACED_IN_PROD',
};
```

The `DUMMY_SECRET_REPLACED_IN_PROD` placeholder is intentional scaffolding from the Sails app generator: a production deployment must replace it with a securely generated secret injected via environment configuration, not hard-code a real value into `config/session.js`.

### Fleet Server Configuration Secrets

`cmd/fleet/config_dump.go` exposes `fleet config_dump`, which prints the fully merged configuration (CLI flags, then environment variables, then config file, then defaults, in that precedence order). Because this can include sensitive values such as the MySQL password or S3 keys, treat its output the same as any other secret-bearing artifact — do not paste it into chat, tickets, or commits. `cmd/fleet/main.go#applyDevFlags` shows the shape of the values involved for local development only (e.g. `cfg.Mysql.Password` defaulting to `insecure`, `cfg.S3.CarvesAccessKeyID`/`CarvesSecretAccessKey` defaulting to `locals3`) — these dev-only defaults are safe precisely because they are never used outside a local docker-compose setup, and must never be mirrored into a real deployment's configuration.

### KMS-Wrapped Server Private Key

As described above, `cmd/fleet/openframe_private_key_kms.go` wraps the Fleet server private key with Google Cloud KMS rather than relying on a plaintext config value, which is the preferred pattern for any new high-value secret this server needs to hold at rest.

### General Rule For New Secrets

When introducing any new credential, token, or key into this repository:

1. Add it to the relevant `.env.example` (not a real `.env`) with a clearly fake placeholder value.
2. Prefer offering a `_FILE`-suffixed alternative for production/container deployments.
3. Never log the raw value; follow FLEETMDM-004's structured-logging rule and ensure the key name, not the value, appears in any log line.
4. If the secret protects server-side cryptographic material (signing keys, MDM private keys), prefer KMS wrapping over storing it as a bare config value, following the `openframe_private_key_kms.go` precedent.

## Endpoint And Fleet-Owned Device Hardening

The `handbook/it/security.md` file documents how Flamingo/Fleet secures its own company-owned endpoints — this is organizational security practice rather than application code, but it is useful context for anyone extending Fleet's own device-management policy features, since it describes the exact posture Fleet is designed to let operators enforce on *their* fleets too:

- **Account recovery** requires live video identity confirmation between a Requester, a Recoverer, and (when needed) an Identifier before any account recovery proceeds, for every company system from internal tools to SaaS accounts.
- **macOS baseline** follows the CIS Benchmark for macOS 12, adapted for a remote team: automatic OS and security updates (postponable up to five times, except for major OS version jumps which are tracked and enforced separately within three months of release), automatic time sync (important for Kerberos/SAML clock-skew tolerances and for log correlation during incident response), an eight-character minimum password length (favoring length over forced complexity, per NIST SP 800-63B), disabled guest access and local service sharing (internet sharing, printer sharing, content caching, media sharing), FileVault full-disk encryption with escrowed recovery keys, Gatekeeper and firewall (with stealth mode and logging) enabled, and a 20-minute-or-less screen-saver inactivity interval with automatic login disabled.
- The guiding principle stated in the handbook is explicit: *"Safe" networks do not exist* — every laptop is assumed to operate on hostile Wi-Fi, so hardening is designed to hold regardless of network trust, rather than relying on perimeter controls.

These policies are enforced through configuration profiles pushed by MDM — the same mechanism (`server/mdm/apple/`, `cmd/fleet/mdm_apple.go` for Apple; `server/mdm/microsoft/` for Windows) that this repository implements for customers' managed fleets, as described in `../../reference/architecture/overview.md`.

---

For local environment setup (including the docker-compose files used for development databases and object storage), see `../setup/environment.md` and `../setup/local-development.md`. For contribution review norms beyond security specifically, see `../contributing/guidelines.md`. For how to enroll hosts and deploy Fleet itself, see `../../getting-started/how-to/enroll-hosts-into-fleet.md`, `../../getting-started/how-to/deploy-fleet-with-docker-compose.md`, and `../../getting-started/how-to/deploy-fleet-on-kubernetes.md`.
