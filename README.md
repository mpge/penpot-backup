<p align="center">
  <img src=".github/icon.svg" alt="penpot-backup" width="96">
</p>

<h1 align="center">penpot-backup</h1>

<h3 align="center">Encrypted backups for self-hosted Penpot.</h3>

<p align="center">
  <a href="docs/install.md"><b>Install</b></a> ·
  <a href="docs/configuration.md"><b>Configuration</b></a> ·
  <a href="docs/restore.md"><b>Restore</b></a> ·
  <a href="docs/security.md"><b>Security</b></a> ·
  <a href="CONTRIBUTING.md"><b>Contributing</b></a>
</p>

<br>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/screenshots/panel-dark.png">
    <img src=".github/screenshots/panel-light.png" alt="The panel after a backup, with the result, a Back up now button and a list of encrypted backups to download" width="100%">
  </picture>
</p>

## What is penpot-backup?

A service that runs next to your Penpot server and backs it up on a schedule, or when you press a button in its Penpot plugin panel. One encrypted archive holds the database, uploaded assets and an importable `.penpot` file for each design.

Archives stay on your server to download, and can also be sent to Backblaze B2 or other S3 storage, or by SFTP. Designs can be committed to Git in a readable form. If you only want Git, use [penpot-git](https://github.com/mpge/penpot-git).

> [!NOTE]
> This is new. CI backs up a real PostgreSQL database, sends it to SFTP and an S3 bucket, restores it and compares the rows, but Penpot's API is a stand-in there. It has not yet been tested against a live Penpot server, so try a restore before you rely on it.

<table>
<tr>
<td width="50%" valign="middle">

### The whole server

The database has accounts, teams, projects and comments. The assets have images and fonts. Each design is also there as a file you can import on its own.

[Restore](docs/restore.md)

</td>
<td width="50%">

```text
restored/
  backup.json
  database.dump
  assets/
  designs/
    aaaaaaaa-....penpot
    bbbbbbbb-....penpot
```

</td>
</tr>
<tr>
<td width="50%">

```bash
BACKUP_PASSPHRASE_FILE=passphrase \
  penpot-backup extract \
  penpot-20261130T030000Z.tar.gz.age \
  restored
```

</td>
<td width="50%" valign="middle">

### Encrypted with age

Archives use [age](https://age-encryption.org), so `age` and `tar` can open them without this program. Use a passphrase, or a public key so the server cannot open its own backups.

[Archives](docs/configuration.md#archives)

</td>
</tr>
<tr>
<td width="50%" valign="middle">

### A copy somewhere else

Send each archive to Backblaze B2 or other S3 storage, or to another server by SFTP, and commit designs to Git. A bucket with Object Lock keeps archives that nobody can delete early.

[Backblaze and S3](docs/backblaze.md) · [SFTP and Git](docs/configuration.md#sftp)

</td>
<td width="50%">

```yaml
S3_ENDPOINT: s3.us-west-004.backblazeb2.com
S3_BUCKET: your-bucket
S3_ACCESS_KEY_ID: your-key-id
S3_SECRET_KEY_FILE: /secrets/s3-secret-key
S3_LOCK_DAYS: "30"
```

</td>
</tr>
</table>

## Features

<table>
<tr>
<td width="33%" valign="top">

**What is backed up**
- PostgreSQL, checked after each dump
- Uploaded assets
- A `.penpot` file for each design
- Each part is optional

</td>
<td width="33%" valign="top">

**Archives**
- Encrypted unless you turn it off
- Passphrase or age public key
- Signed, so a replaced one is refused
- SHA-256 checksum, checked after writing
- Keeps the newest days you ask for
- Never replaces an archive

</td>
<td width="33%" valign="top">

**Destinations**
- Download from the panel
- Backblaze B2 and other S3 storage
- Object Lock, so nobody can delete early
- SFTP, with its own retention
- Git, in readable form
- A failure or hang in one doesn't stop the rest

</td>
</tr>
<tr>
<td width="33%" valign="top">

**Panel**
- Penpot plugin with no Penpot permissions
- Back up now, at most every 10 minutes
- Last result and next run
- Links that work once, for two minutes
- Light and dark

</td>
<td width="33%" valign="top">

**Security**
- Secrets read from files only
- Blocks password guessing
- Checks SSH host keys
- Refuses to run on Penpot's own address
- Assets mounted read-only

</td>
<td width="33%" valign="top">

**Running it**
- Docker image that runs as a normal user
- Read-only container, no capabilities
- Daily time or interval
- Single run from the command line
- Vendored dependencies

</td>
</tr>
</table>

## Built with

<p>
  <img src="https://img.shields.io/badge/Go-00ADD8?style=for-the-badge&logo=go&logoColor=white" alt="Go">
  <img src="https://img.shields.io/badge/PostgreSQL-4169E1?style=for-the-badge&logo=postgresql&logoColor=white" alt="PostgreSQL">
  <img src="https://img.shields.io/badge/Docker-2496ED?style=for-the-badge&logo=docker&logoColor=white" alt="Docker">
</p>

## Quick start

Requires Docker and a self-hosted Penpot 2.12 or newer. Follow [Install](docs/install.md) for the secrets and addresses, then:

```bash
git clone https://github.com/mpge/penpot-backup
cd penpot-backup
docker compose up -d --build
docker compose exec penpot-backup penpot-backup run
```

Serve port 8090 over HTTPS on its own subdomain, and add `https://your-subdomain/manifest.json` in Penpot's plugin manager.

## Learn more

| | |
| --- | --- |
| **Set up** | [Install](docs/install.md) · [Configuration](docs/configuration.md) · [Backblaze and S3](docs/backblaze.md) |
| **Use** | [Restore](docs/restore.md) · [Security](docs/security.md) |
| **Work on it** | [Contributing](CONTRIBUTING.md) · [Tests](docs/tests.md) |

penpot-backup is not affiliated with Penpot.

## License

penpot-backup is open-source software licensed under the [MIT license](LICENSE). The libraries in `vendor/` keep their own licenses.
