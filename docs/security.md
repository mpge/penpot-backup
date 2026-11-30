# Security

- **An archive is the whole instance.** It includes accounts, password hashes and every design. Encryption is on unless you turn it off.
- **Passphrase or key.** A passphrase is stored on the server so scheduled backups can run. With `AGE_RECIPIENT`, only the public key is on the server.
- **Use a subdomain.** Penpot runs plugin panels in a frame that keeps its own origin. A panel on Penpot's address could use your Penpot session, so the service refuses to start there.
- **Use HTTPS.** The panel password is sent with each request. The container port is bound to `127.0.0.1`; put a TLS proxy in front of it.
- **Password.** It is kept in memory while the panel is open. Ten wrong attempts from one address block it for 15 minutes. Set `TRUST_PROXY=true` only behind a proxy that sets `X-Forwarded-For`.
- **Downloads.** Each link works once, within two minutes.
- **SFTP.** The server's key must be in the known hosts file. Use an account that can only reach the backup folder. Anyone who takes over this service can also delete the archives it can reach, so keep one copy it cannot delete.
- **Database.** `pg_dump` only reads. You can give it a role with read access instead of Penpot's own.
- **Container.** It runs as an ordinary user with a read-only file system and no capabilities. Assets are mounted read-only.
