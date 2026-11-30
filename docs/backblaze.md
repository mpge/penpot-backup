# Backblaze B2 and other S3 storage

Any storage with an S3 API works. These steps are for Backblaze B2.

## Create the bucket

1. In Backblaze, create a bucket. Set files to **Private**, default encryption to **Enable** and Object Lock to **Enable**. Object Lock can keep archives safe even from someone who takes over your server.
2. Note the bucket's **Endpoint**, such as `s3.us-west-004.backblazeb2.com`. The region is its middle part, `us-west-004`.
3. Under **Lifecycle Settings**, hide and delete files older than you need, for example 90 days. penpot-backup leaves deletion to this rule unless you set `S3_KEEP`.

## Create a key

Make an application key for this bucket only. With the [command line tool](https://www.backblaze.com/docs/cloud-storage-command-line-tools) you can leave out permission to read and delete:

```bash
b2 key create --bucket your-bucket penpot-backup listBuckets,readBuckets,listFiles,writeFiles,writeFileRetentions
```

It prints the key ID and the application key. Save the application key in `secrets/s3-secret-key`. It is shown once.

This key can add archives. It cannot read or delete them. To restore, use a different key or download from the Backblaze website.

Without `readFiles`, a stolen key cannot download your archives. They are encrypted as well.

## Configure

```yaml
S3_ENDPOINT: s3.us-west-004.backblazeb2.com
S3_REGION: us-west-004
S3_BUCKET: your-bucket
S3_PREFIX: penpot
S3_ACCESS_KEY_ID: your-key-id
S3_SECRET_KEY_FILE: /secrets/s3-secret-key
S3_LOCK_DAYS: "30"
```

With `S3_LOCK_DAYS`, each archive is locked in compliance mode. **Nobody can delete it early, including you**, and it is billed until the lock ends. Start with a small number. The lifecycle rule must keep files at least as long.

## Other services

| Service       | `S3_ENDPOINT`                           | `S3_REGION`        |
| ------------- | --------------------------------------- | ------------------ |
| Amazon S3     | `s3.us-east-1.amazonaws.com`            | Your region        |
| Cloudflare R2 | `ACCOUNT_ID.r2.cloudflarestorage.com`   | `auto`             |
| Wasabi        | `s3.us-east-1.wasabisys.com`            | Your region        |

The end-to-end test uses RustFS, an S3 server. Backblaze and the services above have not been tested yet.
