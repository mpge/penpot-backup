# penpot-backup

Backs up a self-hosted Penpot instance on a schedule, or from a panel inside Penpot. One encrypted archive holds the database, uploaded assets and an importable `.penpot` file for each design.

Archives stay on your server to download, and can also be sent by SFTP. Designs can be committed to Git in a readable form.

If you only want Git, use [penpot-git](https://github.com/mpge/penpot-git).

## Run it

You need Docker, a self-hosted Penpot 2.12 or newer, and a subdomain for the panel.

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

## More

- [Configuration](docs/configuration.md), including SFTP and Git
- [Restore](docs/restore.md)
- [Security](docs/security.md)
- [Tests](docs/tests.md)
