# Install

You need Docker, a self-hosted Penpot 2.12 or newer, and a subdomain for the panel.

To send copies elsewhere, see [Backblaze and S3](backblaze.md) or [SFTP](configuration.md#sftp).

1. Create a `secrets` folder with these files:

    | File             | Contents                                                |
    | ---------------- | ------------------------------------------------------- |
    | `db-password`    | Penpot's database password                              |
    | `penpot-token`   | A Penpot access token                                   |
    | `passphrase`     | Encrypts the archives, at least 16 characters           |
    | `panel-password` | Opens the panel, at least 16 characters                 |

    Keep a copy of the passphrase somewhere else. Without it, the archives cannot be opened. The container runs as user 10001, which must be able to read these files: `sudo chown -R 10001 secrets && sudo chmod -R go= secrets`.

2. Edit the addresses, network and volume in `compose.yaml`.
3. Start it, and make the first backup:

    ```bash
    docker compose up -d --build
    docker compose exec penpot-backup penpot-backup run
    ```

4. Serve port 8090 over HTTPS on the subdomain, then add `https://your-subdomain/manifest.json` in Penpot's plugin manager.

Set `TRUSTED_PROXIES` in `compose.yaml` to the address your proxy connects from. If it is missing, the log names it the first time someone signs in.

[Security](security.md) explains why the panel needs a subdomain. It can be on the same server.

## Without the panel

Run `penpot-backup run` from cron or another scheduler instead of `serve`. It needs no open port, subdomain or panel password.
