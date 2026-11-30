# Tests

```bash
go test ./...
sh e2e/run.sh
```

The end-to-end test needs Docker. It backs up a real PostgreSQL database and assets folder, sends the archive to a real OpenSSH server, a MinIO bucket with Object Lock and a Git repository, checks that a locked archive cannot be deleted and a replaced one is refused, then restores the database and compares the rows. Penpot's API is replaced by a stand-in that follows the 2.19 source.

Dependencies are in `vendor/`, so builds do not download Go modules.
