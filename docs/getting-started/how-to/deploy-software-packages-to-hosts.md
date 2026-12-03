# How to Deploy Software Packages to Hosts

{% raw %}
# How to Deploy Software Packages to Hosts

This task shows a Fleet administrator or IT operator how to build an installer package with the `fleetctl package` command and deliver software to enrolled hosts for self-service or automatic installation. It is performed from a terminal (for building packages) and from the Fleet web console (for uploading and assigning software), by someone who already has an enrolled fleet of hosts and administrative access to Fleet.

## Prerequisites

Before you begin, confirm the following are in place:

- **A running Fleet server.** You can reach its URL (for example the address you use with `--fleet-url`) and you have valid Fleet credentials.
- **`fleetctl` is installed locally.** You will use it from a terminal to build packages. It is distributed as the npm package `fleetctl` (current version `v4.86.2`).
- **An enrollment secret.** Fleet issues an enroll secret per team/global scope; you need it to build a package that enrolls hosts into the right place.
- **Hosts are already enrolled in Fleet**, or you have a package-building workflow ready to enroll new ones — enrolling hosts is a separate task (see `../getting-started/how-to/enroll-hosts-into-fleet.md` if you have not done this yet).
- **Docker Desktop** installed if you intend to build Windows `.msi` packages on macOS. `fleetctl package` uses Docker by default on all macOS architectures for this; Wine is no longer required or installed automatically.
- **Appropriate permissions in the Fleet web console** to upload software installers and create install policies (an administrator or maintainer role, depending on your Fleet configuration).

## Steps

1. Open a terminal and confirm `fleetctl` is available by running `fleetctl --help`.
2. Log in to your Fleet instance from the CLI with `fleetctl login`, supplying your Fleet URL and credentials when prompted, or configure a context non-interactively — see `fleetctl config` for the available options.
3. Build an installer package for the target platform by running `fleetctl package` with the `--type` flag set to the platform you need (for example `pkg` for macOS, `msi` for Windows, `deb` or `rpm` for Linux), the `--fleet-url` flag pointing at your Fleet server, and the `--enroll-secret` flag set to your team or global enroll secret.
4. On macOS, if you are building a `.msi` package, let `fleetctl package` use Docker automatically; do not run the old Wine installer script (`assets/scripts/install-wine.sh`) — it no longer installs anything and only prints a message pointing you to Docker Desktop.
5. Wait for `fleetctl package` to finish; it writes the generated installer file into your working directory.
6. Open the Fleet web console and sign in with your administrator or maintainer account.
7. Navigate to the software management screen in the console and choose the option to add new software, then upload the installer file you built (or point Fleet at an existing package you already host, depending on the option your Fleet version exposes).
8. In the upload form, set the install script, and optionally a post-install script and an uninstall script, if your package needs custom install behavior. Fleet pre-fills sensible defaults for common package types.
9. Choose whether the software should be available for self-service installation by hosts' end users, or installed automatically by enabling the automatic-install policy option, if you want Fleet to detect and install it without end-user action.
10. If you scope the software to specific hosts rather than an entire team, use labels ("Include any", "Include all", or "Exclude any") to target the right hosts when prompted in the upload form.
11. Save/add the software entry in the console. Fleet stores the installer and, if you enabled automatic install, creates an associated policy.
12. Confirm the software reaches hosts by viewing a host's **Host details** page in the console and checking its software and policy status, or by running a live query against the relevant hosts with `fleetctl query` to inspect installed software.
13. If you enabled scripts on the host as part of software installation and the host does not yet support running them, enable scripts on that host using the platform-appropriate script: `enable-scripts-macos.sh` on macOS or `enable-scripts-linux.sh` on Linux, each of which must be run with administrator privileges (for example via `sudo`) because they modify Orbit's system configuration and restart the Orbit service.

## Expected Result

- `fleetctl package` finishes without error and leaves a package file for the chosen `--type` in your working directory, ready to be distributed or uploaded.
- In the Fleet web console, the new software entry appears in the software list for the team or scope you uploaded it to, with its name, type, and install/self-service status visible.
- On a targeted host, the **Host details** page shows the software installed (or pending installation) and, if an automatic-install policy was created, the policy status reflects detection and install results for that host.
- Running `fleetctl query` against the enrolled hosts returns rows confirming the software's presence once osquery has collected the updated inventory.

## Troubleshooting

- **"This script requires administrator privileges. Please run with sudo."** — You ran `enable-scripts-macos.sh` or `enable-scripts-linux.sh` without elevated privileges. Re-run the script with `sudo`.
- **Wine installation message when running `install-wine.sh`.** The script prints that it "no longer installs Wine" and exits with a non-zero status. This is expected: `fleetctl package` builds Windows `.msi` packages using Docker by default on macOS, so install Docker Desktop instead of trying to install Wine. If Docker cannot be used, the script's output points to the upstream WineHQ wiki as a fallback.
- **Package build or upload fails due to a missing or invalid enroll secret.** Verify the enroll secret you passed to `fleetctl package` with `--enroll-secret` matches a secret currently valid for your team or global scope in Fleet.
- **Uninstall or install scripts behave unexpectedly after upload.** The material does not describe a troubleshooting flow for script content validation beyond what the console's upload form reports; review the error message shown in the console's upload form itself, since the underlying validation behavior is not something this document can show you how to work around.
- For anything not covered by the exact message you see, the available material does not show a documented resolution — check the message and screen state in the Fleet web console directly before trying further changes.
{% endraw %}
