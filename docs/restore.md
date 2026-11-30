# Restore

Try this on a spare machine before you need it.

## Open an archive

Keep the archive's original name and put its `.sig` file next to it. Then unpack it into a folder that does not exist yet:

```bash
export BACKUP_PASSPHRASE_FILE=passphrase
export VERIFY_KEY=the-public-key-you-kept
penpot-backup extract penpot-20261130T030000Z.tar.gz.age restored
```

With an age key, set `AGE_IDENTITY_FILE` instead of the passphrase. Without `VERIFY_KEY`, nothing proves who made the archive: only restore it if nobody else could have written to where it was stored. The `.sha256` file detects damage, not tampering.

The standard `age` and `tar` tools open archives too, without these checks.

```text
restored/
  backup.json       when it was made and what is inside
  database.dump     PostgreSQL custom format
  assets/           uploaded files
  designs/          one .penpot file for each design
```

## One design

Find it in `backup.json`, then import its `.penpot` file in Penpot. It is added as a new file.

## The whole instance

Use the same Penpot version as the backup, and the same `PENPOT_SECRET_KEY`. The key is not in the archive, so keep a copy of your Penpot `.env` somewhere safe.

1. Start only PostgreSQL, with an empty database.
2. Load the dump:

    ```bash
    pg_restore --no-owner --exit-on-error --dbname=penpot restored/database.dump
    ```

3. Copy `restored/assets/` into Penpot's assets volume and give the files to Penpot's user, which is 1001 in the official image.
4. Start the rest of Penpot.
