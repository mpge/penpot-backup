package backup

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// S3 copies archives to Backblaze B2, Amazon S3 or anything compatible.
type S3 struct {
	Endpoint  string // Host name, such as s3.us-west-004.backblazeb2.com.
	Region    string
	Bucket    string
	Prefix    string
	AccessKey string
	SecretKey string
	Keep      int // Days to keep. Zero never deletes.
	LockDays  int // Days the bucket must refuse to delete an archive.

	// For tests.
	transport http.RoundTripper
	now       func() time.Time
}

// Name identifies the destination in messages.
func (s *S3) Name() string { return "S3" }

func (s *S3) client() (*minio.Client, error) {
	transport := s.transport
	if transport == nil {
		transport = &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			TLSHandshakeTimeout:   30 * time.Second,
			ResponseHeaderTimeout: 5 * time.Minute,
			MaxIdleConnsPerHost:   4,
		}
	}
	return minio.New(s.Endpoint, &minio.Options{
		Creds:     credentials.NewStaticV4(s.AccessKey, s.SecretKey, ""),
		Secure:    true,
		Region:    s.Region,
		Transport: transport,
	})
}

func (s *S3) key(name string) string { return path.Join(s.Prefix, name) }

// Store uploads the files and, if asked to, removes the oldest archives.
func (s *S3) Store(ctx context.Context, files []string) error {
	c, err := s.client()
	if err != nil {
		return err
	}
	for _, source := range files {
		if err := s.upload(ctx, c, source); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(source), err)
		}
	}
	if s.Keep == 0 {
		return nil
	}
	return s.prune(ctx, c, filepath.Base(files[0]))
}

func (s *S3) upload(ctx context.Context, c *minio.Client, source string) error {
	f, err := os.Open(source)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	// The service checks each part against its checksum before accepting it.
	opts := minio.PutObjectOptions{ContentType: "application/octet-stream", SendContentMd5: true, PartSize: 64 << 20, NumThreads: 2}
	if s.LockDays > 0 {
		opts.Mode = minio.Compliance
		opts.RetainUntilDate = s.time().AddDate(0, 0, s.LockDays).UTC()
	}
	res, err := c.PutObject(ctx, s.Bucket, s.key(info.Name()), f, info.Size(), opts)
	if err != nil {
		return err
	}
	if res.Size != info.Size() {
		return fmt.Errorf("uploaded %d of %d bytes", res.Size, info.Size())
	}
	return nil
}

func (s *S3) time() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *S3) prune(ctx context.Context, c *minio.Client, just string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	prefix := s.key("penpot-")
	var names []string
	for obj := range c.ListObjects(ctx, s.Bucket, minio.ListObjectsOptions{Prefix: prefix}) {
		if obj.Err != nil {
			return obj.Err
		}
		if len(names) >= 100_000 {
			return errors.New("too many objects to list")
		}
		name := strings.TrimPrefix(strings.TrimPrefix(obj.Key, s.Prefix), "/")
		if archiveName.MatchString(name) {
			names = append(names, name)
		}
	}
	var errs []error
	for _, name := range expired(names, s.Keep, s.time()) {
		if name == just {
			continue
		}
		for _, ext := range append([]string{""}, sidecars...) {
			errs = append(errs, c.RemoveObject(ctx, s.Bucket, s.key(name+ext), minio.RemoveObjectOptions{}))
		}
	}
	return errors.Join(errs...)
}
