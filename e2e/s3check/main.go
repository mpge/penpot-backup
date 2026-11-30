// Command s3check prepares and inspects the test bucket.
package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

const bucket = "backups"

func main() {
	ctx := context.Background()
	c, err := minio.New("s3:9000", &minio.Options{Creds: credentials.NewStaticV4("e2e-access", "e2e-secret-key", ""), Secure: true})
	check(err)
	switch os.Args[1] {
	case "make":
		check(c.MakeBucket(ctx, bucket, minio.MakeBucketOptions{ObjectLocking: true}))
	case "sum":
		obj, err := c.GetObject(ctx, bucket, os.Args[2], minio.GetObjectOptions{})
		check(err)
		h := sha256.New()
		_, err = io.Copy(h, obj)
		check(err)
		fmt.Printf("%x\n", h.Sum(nil))
	case "locked":
		// An unlocked object can be deleted, so a refusal below is the lock.
		put, err := c.PutObject(ctx, bucket, "control", strings.NewReader("x"), 1, minio.PutObjectOptions{})
		check(err)
		check(c.RemoveObject(ctx, bucket, "control", minio.RemoveObjectOptions{VersionID: put.VersionID}))
		info, err := c.StatObject(ctx, bucket, os.Args[2], minio.StatObjectOptions{})
		check(err)
		if err := c.RemoveObject(ctx, bucket, os.Args[2], minio.RemoveObjectOptions{VersionID: info.VersionID}); err == nil {
			log.Fatal("a locked archive was deleted")
		}
	}
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
