# Security

Report a problem privately through GitHub's **Report a vulnerability** button, if it is there, or open an issue asking for a private contact.

## What protects the backups

- **Encryption.** An archive is the whole instance, including accounts and password hashes. Encryption is on unless you turn it off. A passphrase is stored on the server so scheduled backups can run. With `AGE_RECIPIENT`, only the public key is there.
- **Signatures.** Encryption with a public key does not prove who made an archive, because anyone can have that key. Make a signing key with `penpot-backup keygen`, set `SIGNING_KEY_FILE` on the server, and keep the printed `VERIFY_KEY` somewhere else. Then `extract` refuses archives that were changed, renamed or made by someone else. The `.sha256` file only detects damage.
- **Restoring runs the database dump.** A forged dump could run commands in your database server, so verify before restoring. `extract` also refuses an unencrypted archive when a key is set, and one whose contents do not match the date in its name.
- **Deletion.** The newest days are kept, each with its first and last archive. Extra backups made in one day cannot push out earlier days. Someone who controls this service for longer than `KEEP` days could still rotate them out locally and over SFTP, so keep one copy it cannot delete: S3 with `S3_LOCK_DAYS`, or a key without delete permission. See [Backblaze](backblaze.md).
- **Leftovers.** While a backup runs, the dump is on disk unencrypted in a private folder. A run that was killed is cleaned up when the service next starts or runs.

## What protects the panel

- **Use a subdomain.** Penpot runs plugin panels in a frame that keeps its own origin. A panel on Penpot's host name could use your Penpot session, so the service refuses to start there, on any port. The subdomain can be on the same server.
- **Use HTTPS.** The panel password is sent with each request. The container port is bound to `127.0.0.1`; put a TLS proxy in front of it.
- **Password.** Ten wrong attempts from one address block that address for 15 minutes. For IPv6 the whole /64 network counts as one address.
- **Proxy.** Set `TRUSTED_PROXIES` to the address your proxy connects from. Otherwise everyone behind it shares one limit, and someone else's wrong passwords can lock you out.
- **Downloads.** Each link works once, within two minutes.
- **Backups started from the panel** are at least 10 minutes apart.

## What protects the rest

- **Penpot and Git tokens** are sent only to the addresses you set. Redirects are refused, except to signed S3 downloads, which do not get the token.
- **SFTP.** The server's key must be in the known hosts file. Use an account that can only reach the backup folder.
- **S3.** Always HTTPS. Each upload is checked by the service before it is accepted.
- **Database.** `pg_dump` only reads. You can give it a role with read access instead of Penpot's own.
- **Hangs.** A destination is stopped after an hour and a run after four. One failing design or destination does not stop the rest.
- **Container.** It runs as an ordinary user with a read-only file system, no capabilities, and limits on memory and processes. Assets are mounted read-only, and links among them are not followed.

## Not covered

- One password opens the panel. There are no separate users.
- Nothing is emailed when a backup fails. Check the panel or the log.
- Someone with full control of the server can read what is on it, including a passphrase stored there.
