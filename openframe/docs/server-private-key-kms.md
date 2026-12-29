# Server private key through Cloud KMS

Fleet encrypts its stored secrets in MySQL with the server private key: the APNs and SCEP keys in
`mdm_config_assets`, `ca_config_assets`, certificate authority credentials, ABM and VPP tokens,
secret variables, recovery-lock and managed local account passwords. Upstream reads that key from
`FLEET_SERVER_PRIVATE_KEY` or from AWS Secrets Manager. This fork can instead keep the key in MySQL,
wrapped with a Google Cloud KMS key, so the plaintext key exists only in the Fleet process memory.

## Configuration

| Env var | YAML key | Description |
|---------|----------|-------------|
| `FLEET_SERVER_PRIVATE_KEY_KMS_KEY` | `server.private_key_kms_key` | Full Cloud KMS key name, `projects/<project>/locations/<location>/keyRings/<ring>/cryptoKeys/<key>`, without a key version. |

It cannot be combined with `server.private_key` or `server.private_key_arn`; Fleet refuses to start
if it is. The KMS client uses Application Default Credentials (Workload Identity on GKE). The
Fleet service account needs `roles/cloudkms.cryptoKeyEncrypterDecrypter` on that key.

## Boot

Before the datastore is created, `fleet serve` opens a short MySQL connection and reads
`openframe_server_private_key_wraps` (fork migration `20261220000001`): one row per Cloud KMS key, each
holding the same server private key wrapped with that key.

- **A row for the configured key:** Cloud KMS decrypts its `wrapped_key` and the result becomes
  `config.Server.PrivateKey`. If it can't be decrypted, Fleet refuses to start.
- **Rows, but none for the configured key:** Fleet takes the MySQL lock `openframe_server_private_key`,
  unwraps the first stored wrap it can decrypt, wraps the key with the configured key and stores that
  row, and logs a warning with both key names, so that a mistyped key name shows up in the log. If it
  can decrypt none, it logs a warning that names each key it tried and starts without the server private
  key: what needs it fails on this server, and nothing is encrypted with a second key. The stored Apple
  MDM flags, which every Fleet on the database reads, stay as they are. The next start tries again.
- **No rows:** under the same lock, if any table above already holds rows, Fleet refuses to start,
  because those rows are encrypted with another key. Otherwise it generates 32 random bytes (base64,
  like `openssl rand -base64 32`), wraps them with the configured key and stores the row. Servers and
  clusters starting together wait for the lock, so they all end up with the key of the first one.
- **No table:** Fleet refuses to start and asks for `fleet prepare db`.

Migration `20261220000001` copies the row of the earlier single-row table `openframe_server_private_key`
(migration `20261116000001`) into the new table. Fleet no longer reads or writes the old table.

A tenant's Windows MDM key is not among these secrets: Cloud KMS wraps it directly, by default with the key
named here, see [mysql-multitenancy-feature.md](mysql-multitenancy-feature.md). Only pairs stored before that change still
need the server private key, until they move.

Cloud KMS calls carry CRC32C checksums and a fixed additional authenticated data string, and are
retried for up to a minute; 400, 401, 403, 404 and 412 answers fail at once. The key is never logged.

## Operations

- Fleet clusters on one MySQL database may use one KMS key each. A new cluster needs
  `roles/cloudkms.cryptoKeyEncrypterDecrypter` on its own key only: it starts without the server private
  key and serves its tenants' Windows MDM. To give it the server private key as well, for Apple MDM and
  the other secrets above, grant it `roles/cloudkms.cryptoKeyDecrypter` on a key that already has a row
  for one start; once its own row exists, that grant can be removed. Do that for every cluster when
  Apple MDM is on: its scheduled jobs run on one server of the database at a time, any of them.
- Every wrap protects the same key: anyone who can decrypt any stored wrap can read the secrets of
  every cluster on the database.
- Deleting a cluster's row is safe while another row remains, but the cluster adds it again only with a
  decrypt grant on that other key; without the grant its next start has no server private key.
- Rotating the KMS key (new primary version) is safe: the ciphertext names its version. Never
  disable or destroy a version that wrapped the stored key, or Fleet cannot start and the stored
  secrets are lost.
- A database restored into another environment needs access to the original KMS key.
- The `fleet` subcommands that read `server.private_key` directly (`mdm_apple.go`) do not use this
  path.
- An environment that already has data encrypted with `FLEET_SERVER_PRIVATE_KEY` cannot switch to
  KMS with this change: there is no import of an existing key.
