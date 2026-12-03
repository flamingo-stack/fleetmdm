# How to Manage Fleet Configuration with GitOps

This task shows an administrator how to define Fleet's settings, teams, policies, queries, scripts and software as YAML files in a Git repository and push them to a Fleet server with the `fleetctl gitops` command, so that configuration changes are reviewed, versioned and applied consistently instead of made by hand in the UI.

## Prerequisites

- You have `fleetctl` installed and can run it from a terminal (it ships as the `fleetctl` command; the project publishes it as the npm package `fleetctl`).
- You have a running Fleet server and its URL (for example the address printed by `make serve` in local development, `https://localhost:8080` by default).
- You have a Fleet API-only or admin account and have either run `fleetctl login` against that server, or you have the environment variables the command needs (an API token, and the server URL) ready to pass on the command line.
- You, or your organization, already have (or are about to create) one or more GitOps YAML files that describe your Fleet configuration: a global config file (commonly named `default.yml`) and, for a Premium license, optional per-team files (for example a file whose name becomes a team, plus a `no-team.yml` or `unassigned.yml` file for hosts with no team).
- If you are starting from an existing Fleet instance and want YAML files that already match it, you can generate them first with `fleetctl generate-gitops` rather than writing them from scratch.
- You know whether your Fleet license is Premium: team-scoped files and label targeting (`labels_include_any`, `labels_include_all`, `labels_exclude_any`, `labels_exclude_all`) are Premium-only; a free license only accepts the global config.

## Steps

1. Open a terminal and confirm you can reach your Fleet server, for example by running `fleetctl login` (or confirm you already have a valid session/API token for it).
2. If you do not yet have GitOps YAML files for this Fleet instance, run `fleetctl generate-gitops` with the `--dir` flag pointing at an empty (or `--force`-overwritten) local directory, so the command exports your current server configuration into files you can then edit.
3. Edit the generated or hand-written YAML files in your working directory: adjust the global file (`default.yml`), any per-team files, and — if you use teams — the `unassigned.yml` file for hosts with no team (the deprecated `no-team.yml` name still works but is reported with a deprecation notice).
4. Validate your changes without touching the server by running `fleetctl gitops -f <path-to-file>` with the `--dry-run` flag, repeating the `-f` flag once per file when you have more than one (for example one `-f` for `default.yml` and one `-f` per team file).
5. Review the command's output in your terminal: it prints messages such as the deprecation notice for `no-team.yml`, and it stops with an error if something in the files is invalid (see Troubleshooting below).
6. Apply the configuration for real by running `fleetctl gitops` again with the same `-f` flags but without `--dry-run`.
7. Add `--delete-other-fleets` (aliased as `--delete-other-teams`) to the command only when you intend Fleet to delete any team on the server that is not represented by one of the `-f` files in this run; omit it if you are only updating a subset of teams.
8. If your organization's GitOps files reference secrets, confirm any `FLEET_SECRET_*` environment variables the files expect are set in the shell (or CI job) before you run the apply step, since the command reads them from the environment.
9. If you maintain your GitOps files in source control, commit the change and let your normal review process (pull request, CI check) run `fleetctl gitops --dry-run` before the change is merged and the real `fleetctl gitops` run is applied.
10. After the run finishes, confirm the change took effect by generating the configuration again with `fleetctl generate-gitops --print` (or by checking the relevant screen in the Fleet web console) and comparing it against what you intended to apply.

## Expected Result

A successful `fleetctl gitops` run prints `Generating GitOps configuration files...`-style progress (for `generate-gitops`) or, for an apply run, completes without an error and without printing any of the error messages listed under Troubleshooting. When Fleet re-applies a team's configuration to pick up VPP app changes, you will see the message `[!] re-applying configs for team <team-name> to set VPP apps` in the output; this is expected and not a failure. When you use the deprecated `no-team.yml` filename, you will see `[!] no-team.yml is deprecated; please ensure the fleet name has been updated to 'Unassigned' and rename the file to 'unassigned.yml'.`

## Troubleshooting

- **`No positional arguments are allowed. To load multiple config files, use one -f flag per file.`** — you passed a file path as a bare argument instead of after `-f`; repeat `-f <file>` for every GitOps file instead.
- **`-f must be specified`** — the command was run with no `-f` flag at all; add at least one `-f <path-to-file>`.
- **`file name cannot be empty`** — one of the values given to `-f` was blank; check the flag's value.
- **`Only one of 'no-team.yml' or 'unassigned.yml' can be provided. Use 'unassigned.yml'; 'no-team.yml' is deprecated.`** — you passed both files in the same run; keep only `unassigned.yml`.
- **`'controls' cannot be set on both global config and on no-team.yml` (or `unassigned.yml`)** — move the `controls` section out of one of the two files; it may only be defined in one place.
- **`'controls' must be set on global config, no-team.yml or unassigned.yml`** (wording varies slightly depending on which files are present) — add a `controls` section to your global config or to the unassigned-hosts file.
- **`policy "<name>" uses 'labels_include_any', which is only available in Fleet Premium`** (and the equivalent messages for `labels_include_all`, `labels_exclude_any`, `labels_exclude_all` on policies or queries) — remove the label-targeting keys, or apply the file against a Fleet Premium license.
- **`Directory <dir> is not empty. Use --force to overwrite.`** (from `fleetctl generate-gitops`) — point `--dir` at an empty directory, or re-run with `--force` if you are intentionally overwriting existing files.
- **`Either --dir or --key must be specified` / `Only one of --dir or --key may be specified`** (from `fleetctl generate-gitops`) — pass exactly one of the two flags.
- **`You are not authorized to run this command. Please contact your administrator.`** — `fleetctl generate-gitops` requires a global admin account; log in as one or ask an admin to run it.
- **`duplicate fleet names in GitOps files: "<file-a>" and "<file-b>" both resolve to the same fleet name. Fleet names must differ by more than letter case.`** — rename one of the two team files so the team names are not the same once case is ignored.
- **`global config must be provided alongside no-team.yml`** (or `unassigned.yml`) — include your global config file's `-f` flag in the same run as the unassigned-hosts file.

The material available here does not show how to resolve every possible GitOps validation error (for example, errors specific to certificate authorities, VPP tokens, or software/library references); when `fleetctl gitops` reports an error not listed above, read its message carefully since the command reports the offending file and field directly.
