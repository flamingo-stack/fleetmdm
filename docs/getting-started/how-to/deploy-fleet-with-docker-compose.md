# How to Deploy Fleet with Docker Compose

th
Deploy a local Fleet server instance using Docker Compose, a task for a developer or administrator who wants to run Fleet and its supporting services (MySQL, Redis, and related tools) on their own machine for development or evaluation.

## Prerequisites

Before you begin, check that you have the following in place:

- **Docker and Docker Compose installed.** You can check this by running `docker --version` and `docker compose version` in a terminal.
- **A local clone of the repository**, created with:
  ```bash
  git clone https://github.com/flamingo-stack/fleetmdm.git
  cd fleetmdm
  ```
- **Go installed** (the repository's `go.mod` requires Go 1.26.6), since the Fleet server binary is built locally with `make` before `docker-compose.yml` services are started.
- **Ports free on your machine.** The default `docker-compose.yml` publishes services on `127.0.0.1` at: `3306` (MySQL), `3307` (test MySQL), `3310` (replica test MySQL), `8025`/`1025` (MailHog web/SMTP), `8026`/`1026` (Mailpit web/SMTP), `8028`/`1027` (smtp4dev web/SMTP), `6379` (Redis), `9080`/`9443` (SAML IdP HTTP/HTTPS), `5678` (cAdvisor), `9090` (Prometheus), `4566`/`4571` (LocalStack), and `9000`/`9001` (S3-compatible storage). If anything is already bound to these ports, stop it first or override the port with the corresponding `FLEET_*_PORT` environment variable before starting.
- **Enough disk space** for Docker volumes: the compose file defines a `mysql-persistent-volume` volume for MySQL data and a `data-s3` volume for the S3-compatible storage service.

## Steps

1. Open a terminal and change into the root of your `fleetmdm` checkout (the directory that contains `docker-compose.yml` and the `Makefile`).
2. Start the backing services defined in `docker-compose.yml` by running `docker compose up` (add `-d` to run them in the background). This brings up the `mysql`, `redis`, `mailhog`, `mailpit`, `smtp4dev_test`, `saml_idp`, `cadvisor`, `prometheus`, `localstack`, and `s3` containers.
3. Wait until the terminal output (or `docker compose ps`) shows the `mysql` and `redis` containers are up and accepting connections before continuing.
4. Build the Fleet server and `fleetctl` binaries by running `make build` from the repository root. This compiles both binaries into the `build/` directory.
5. Start the Fleet server against the Docker Compose services by running `make serve` (an alias `make up` does the same thing). On first run with no saved arguments, this starts the server with `./build/fleet serve --server_address=localhost:8080 --dev --dev_license`, which the Makefile also records to `~/.fleet/last-serve-invocation` so the same invocation repeats next time you run `make serve` with no extra arguments.
6. To see every available flag for the `fleet serve` command, run `make serve HELP=1` (this just prints `./build/fleet serve --help`). To display the last-used `fleet serve` command without starting it, run `make serve SHOW=1`. To clear the saved invocation and fall back to the default `--dev --dev_license` command, run `make serve RESET=1`.
7. If you need the server reachable from another machine on your network rather than only on `localhost`, run `make serve USE_IP=1`, which adds a `--server_address` flag pointing at your host machine's `en0` network interface IP on port `8080` (macOS only, since it uses `ipconfig getifaddr en0`).
8. Open a web browser and navigate to the address the server printed (by default, `http://localhost:8080`) to reach the Fleet web console.

## Expected Result

When `docker compose up` succeeds, the terminal shows each service (`mysql`, `redis`, `mailhog`, `mailpit`, `smtp4dev_test`, `saml_idp`, `cadvisor`, `prometheus`, `localstack`, `s3`) reporting it is up, with their mapped ports visible in `docker compose ps`.

When `make serve` succeeds, the terminal prints the saved invocation line (for example `./build/fleet serve --server_address=localhost:8080 --dev --dev_license`) followed by the Fleet server's own startup log output, and the process keeps running in the foreground. Loading the printed server address in a browser shows the Fleet login or setup screen.

## Troubleshooting

- **A port is already in use when running `docker compose up`.** Docker reports that it cannot bind a port (for example `3306` or `6379`). Stop whatever local service is using that port, or set the corresponding override variable (such as `FLEET_MYSQL_PORT`, `FLEET_REDIS_PORT`, `FLEET_MAILHOG_WEB_PORT`, `FLEET_MAILHOG_SMTP_PORT`, `FLEET_S3_PORT`) before rerunning `docker compose up`.
- **`make serve` exits without starting the server.** This happens if `make build` was never run and `NO_BUILD` was not set — by default `make serve` runs `make fleet` first, so confirm the `build/fleet` binary exists under `build/` if the build step appears to have been skipped.
- **You want to test against MariaDB or an Apple-silicon Mac instead of the default MySQL image.** The material in `docker-compose.yml` notes you can set the `FLEET_MYSQL_IMAGE` environment variable to `mariadb:10.6` (unofficial) or, on macOS M1, set `FLEET_MYSQL_IMAGE=arm64v8/mysql:oracle` together with `FLEET_MYSQL_PLATFORM=linux/arm64/v8` before running `docker compose up`.
- **You need to rebuild Wine-based Windows packaging and see a script telling you it "no longer installs Wine."** This is expected: `assets/scripts/install-wine.sh` now prints that `fleetctl package` uses Docker by default to build `.msi` packages on macOS, and exits; it no longer attempts a Homebrew-based Wine install.
- For anything beyond local Docker Compose, such as running Fleet on Kubernetes, the material does not cover that setup in this document; a different deployment path is described in the Kubernetes deployment how-to instead.

