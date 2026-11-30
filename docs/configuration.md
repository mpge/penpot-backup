# Configuration

Settings are environment variables. Secrets are read from files named by the `_FILE` variables. They are never read from the environment itself.

## What to back up

| Variable            | Default   | Meaning                                                           |
| ------------------- | --------- | ----------------------------------------------------------------- |
| `PENPOT_URL`        | Required  | Address you open Penpot at                                        |
| `PENPOT_TOKEN_FILE` |           | Access token, for `.penpot` files and Git                         |
| `DB_HOST`           |           | PostgreSQL host. Empty skips the database                         |
| `DB_PORT`           | `5432`    |                                                                   |
| `DB_NAME`           | `penpot`  |                                                                   |
| `DB_USER`           | `penpot`  |                                                                   |
| `DB_PASSWORD_FILE`  |           | Required with `DB_HOST`                                           |
| `ASSETS_DIR`        |           | Penpot's assets folder, mounted read-only. Needs the database too |

The token covers the files its owner can edit. The database and assets cover the whole instance, including accounts, teams, comments and fonts. If Penpot stores assets in S3, leave `ASSETS_DIR` empty and back up the bucket separately.

`pg_dump` must be the same major version as your server or newer. The image uses PostgreSQL 15; build with `--build-arg POSTGRES_IMAGE=postgres:16-alpine` for another version.

## Archives

| Variable                 | Default | Meaning                                                        |
| ------------------------ | ------- | -------------------------------------------------------------- |
| `BACKUP_PASSPHRASE_FILE` |         | Passphrase that encrypts and opens archives                    |
| `AGE_RECIPIENT`          |         | Or an [age](https://age-encryption.org) public key, so this server cannot open its own archives |
| `ALLOW_UNENCRYPTED`      | `false` | Allow archives without either                                  |
| `SIGNING_KEY_FILE`       |         | Key made by `penpot-backup keygen`, to prove who made an archive |
| `KEEP`                   | `14`    | Days of local archives to keep                                 |
| `DATA_DIR`               | `data`  | Where archives and the Git working copy live                   |

Each kept day keeps its first and last archive. Archives dated more than a day ahead are never counted or deleted. One process at a time can use a data folder.

`extract` reads `BACKUP_PASSPHRASE_FILE` or `AGE_IDENTITY_FILE`, `VERIFY_KEY` and `ALLOW_UNENCRYPTED`. See [Restore](restore.md).

## SFTP

| Variable                | Default          | Meaning                              |
| ----------------------- | ---------------- | ------------------------------------ |
| `SFTP_HOST`             |                  | Empty turns SFTP off                 |
| `SFTP_PORT`             | `22`             |                                      |
| `SFTP_USER`             |                  | Required                             |
| `SFTP_DIR`              | `penpot-backups` | Folder on the other server           |
| `SFTP_KEY_FILE`         |                  | Private key without a passphrase     |
| `SFTP_PASSWORD_FILE`    |                  | Or a password                        |
| `SFTP_KNOWN_HOSTS_FILE` |                  | Required. Host keys to trust         |
| `SFTP_KEEP`             | `KEEP`           | Days of archives to keep there       |

## S3 and Backblaze

[Backblaze](backblaze.md) has a step-by-step setup.

| Variable             | Default  | Meaning                                                                       |
| -------------------- | -------- | ----------------------------------------------------------------------------- |
| `S3_BUCKET`          |          | Empty turns S3 off                                                            |
| `S3_ENDPOINT`        | Required | Host name, such as `s3.us-west-004.backblazeb2.com`. HTTPS is always used     |
| `S3_REGION`          |          | Such as `us-west-004`                                                         |
| `S3_PREFIX`          |          | Folder in the bucket                                                          |
| `S3_ACCESS_KEY_ID`   | Required | Key ID                                                                        |
| `S3_SECRET_KEY_FILE` | Required | Secret or application key                                                     |
| `S3_LOCK_DAYS`       | `0`      | Days the bucket refuses to delete each archive. The bucket needs Object Lock  |
| `S3_KEEP`            | `0`      | Days of archives to keep. `0` never deletes, so a bucket rule can             |

## Git

Set `GIT_REMOTE` to turn it on. The other `GIT_` settings are the same as in [penpot-git](https://github.com/mpge/penpot-git/blob/main/docs/configuration.md). Git holds designs in readable form, so use a private repository.

## Panel and schedule

| Variable              | Default  | Meaning                                                     |
| --------------------- | -------- | ----------------------------------------------------------- |
| `PANEL_URL`           | Required | HTTPS address of the panel, on a different host than Penpot |
| `PANEL_PASSWORD_FILE` | Required | At least 16 characters                                      |
| `TRUSTED_PROXIES`     |          | Addresses or networks whose `X-Forwarded-For` is believed, such as `172.18.0.1` |
| `SCHEDULE`            | `03:00`  | A daily time, an interval such as `6h`, or `off`            |
| `TZ`                  | UTC      | Time zone for the daily time                                |
| `LISTEN`              | `:8090`  |                                                             |

If a design or a destination fails, the rest is still saved and the panel shows the error. `backup.json` lists designs that are missing. A destination is stopped after an hour, and a run after four. Nothing is emailed, so check the panel or watch the container log.
