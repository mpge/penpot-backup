package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/mpge/penpot-git/lock"
	"github.com/mpge/penpot-git/penpot"
	"golang.org/x/crypto/ssh"
)

const otherID = "bbbbbbbb-0000-0000-0000-000000000002"

// two lists a design that exports and one that does not.
type two struct{ designs }

func (t *two) Files(context.Context) ([]penpot.File, error) {
	return []penpot.File{{ID: id, Name: "Good"}, {ID: otherID, Name: "Broken"}}, nil
}

func (t *two) Export(ctx context.Context, fileID string, dst *os.File) error {
	if fileID == otherID {
		return errors.New("boom")
	}
	return t.designs.Export(ctx, fileID, dst)
}

func TestOneBrokenDesignDoesNotStopTheBackup(t *testing.T) {
	r := runner(t, Options{Designs: &two{}})
	_, err := r.Run(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), `"Broken": boom`) || !strings.Contains(err.Error(), "was saved") {
		t.Fatalf("got %v", err)
	}
	all, _ := r.Archives()
	if len(all) != 1 {
		t.Fatalf("%v", all)
	}
	out := filepath.Join(t.TempDir(), "o")
	if err := Extract(filepath.Join(r.dir, all[0].Name), out, ExtractOptions{AllowPlaintext: true}); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(filepath.Join(out, "backup.json"))
	if !strings.Contains(string(body), `"failed"`) || !strings.Contains(string(body), otherID) {
		t.Errorf("%s", body)
	}
}

// forge builds an archive as someone without the keys would.
func forge(t *testing.T, name string, created time.Time, recipients ...age.Recipient) string {
	t.Helper()
	var buf bytes.Buffer
	var out io.Writer = &buf
	var enc io.WriteCloser
	if len(recipients) > 0 {
		var err error
		if enc, err = age.Encrypt(&buf, recipients...); err != nil {
			t.Fatal(err)
		}
		out = enc
	}
	zw := gzip.NewWriter(out)
	tw := tar.NewWriter(zw)
	for n, body := range map[string]string{"database.dump": "EVIL DUMP", "backup.json": fmt.Sprintf(`{"created":%q}`, created.Format(time.RFC3339))} {
		tw.WriteHeader(&tar.Header{Name: n, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(body))
	}
	tw.Close()
	zw.Close()
	if enc != nil {
		enc.Close()
	}
	file := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(file, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

var noon = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

func TestReplacedArchivesAreRefused(t *testing.T) {
	recipient, identity := passphrase(t)
	keys, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	public, private, _ := ed25519.GenerateKey(nil)
	_, stranger, _ := ed25519.GenerateKey(nil)
	const name, plain = "penpot-20261101T120000Z.tar.gz.age", "penpot-20261101T120000Z.tar.gz"
	sign := func(file string, key ed25519.PrivateKey, as string) string {
		sum, _ := checksum(file)
		os.WriteFile(file+".sig", []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, signedText(as, sum)))), 0o600)
		return file
	}
	for what, c := range map[string]struct {
		file string
		o    ExtractOptions
	}{
		"plaintext with a key set":               {forge(t, plain, noon), ExtractOptions{Identities: []age.Identity{identity}}},
		"plaintext named as encrypted":           {forge(t, name, noon), ExtractOptions{Identities: []age.Identity{identity}}},
		"plaintext even if allowed":              {forge(t, plain, noon), ExtractOptions{Identities: []age.Identity{identity}, AllowPlaintext: true}},
		"plaintext without permission":           {forge(t, plain, noon), ExtractOptions{}},
		"made with the public key":               {forge(t, name, noon, keys.Recipient()), ExtractOptions{Identities: []age.Identity{keys}, VerifyKey: public}},
		"signed by someone else":                 {sign(forge(t, name, noon, keys.Recipient()), stranger, name), ExtractOptions{Identities: []age.Identity{keys}, VerifyKey: public}},
		"signed under another name":              {sign(forge(t, name, noon, keys.Recipient()), private, plain), ExtractOptions{Identities: []age.Identity{keys}, VerifyKey: public}},
		"an older archive with its name changed": {forge(t, name, noon.AddDate(0, -1, 0), recipient), ExtractOptions{Identities: []age.Identity{identity}}},
		"an unexpected name":                     {forge(t, "backup.age", noon, recipient), ExtractOptions{Identities: []age.Identity{identity}}},
	} {
		out := filepath.Join(t.TempDir(), "o")
		if err := Extract(c.file, out, c.o); err == nil {
			t.Errorf("accepted: %s", what)
		}
		if _, err := os.Stat(out); err == nil {
			t.Errorf("left files behind: %s", what)
		}
	}
	good := sign(forge(t, name, noon, keys.Recipient()), private, name)
	if err := Extract(good, filepath.Join(t.TempDir(), "o"), ExtractOptions{Identities: []age.Identity{keys}, VerifyKey: public}); err != nil {
		t.Errorf("refused a signed archive: %v", err)
	}
}

func TestRunsSignArchives(t *testing.T) {
	public, private, _ := ed25519.GenerateKey(nil)
	remote := &destination{}
	r := runner(t, Options{Designs: &designs{}, SigningKey: private, Remote: []Destination{remote}})
	if _, err := r.Run(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	all, _ := r.Archives()
	if err := Extract(filepath.Join(r.dir, all[0].Name), filepath.Join(t.TempDir(), "o"), ExtractOptions{AllowPlaintext: true, VerifyKey: public}); err != nil {
		t.Error(err)
	}
	if strings.Join(remote.got, " ") != all[0].Name+" "+all[0].Name+".sha256 "+all[0].Name+".sig" {
		t.Errorf("sent %v", remote.got)
	}
}

func TestExtraRunsCannotPushOutEarlierDays(t *testing.T) {
	r := runner(t, Options{Designs: &designs{}, Keep: 3})
	at := func(day, hour int) {
		r.now = func() time.Time { return time.Date(2026, 11, day, hour, 0, 0, 0, time.UTC) }
		if _, err := r.Run(context.Background(), ""); err != nil {
			t.Fatal(err)
		}
	}
	for day := 1; day <= 3; day++ {
		at(day, 3)
	}
	for hour := 4; hour < 23; hour++ {
		at(3, hour)
	}
	var got []string
	all, _ := r.Archives()
	for _, a := range all {
		got = append(got, a.Name[7:18])
	}
	if strings.Join(got, " ") != "20261103T22 20261103T03 20261102T03 20261101T03" {
		t.Errorf("%v", got)
	}
}

func TestFutureNamesDeleteNothing(t *testing.T) {
	r := runner(t, Options{Designs: &designs{}, Keep: 2})
	r.now = func() time.Time { return noon }
	for i := range 5 {
		os.WriteFile(filepath.Join(r.dir, fmt.Sprintf("penpot-9999010%dT000000Z.tar.gz", i+1)), nil, 0o600)
	}
	if _, err := r.Run(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if !fileExists(filepath.Join(r.dir, "penpot-20261101T120000Z.tar.gz")) {
		t.Error("the new backup was deleted")
	}
}

func TestLeftoversAreRemoved(t *testing.T) {
	r := runner(t, Options{Designs: &designs{}})
	left := filepath.Join(r.opts.DataDir, workPrefix+"123")
	os.MkdirAll(left, 0o700)
	os.WriteFile(filepath.Join(left, "database.dump"), []byte("secret"), 0o600)
	if err := r.Clean(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(left); err == nil {
		t.Error("a plaintext dump was left on disk")
	}
}

func TestOneRunPerDataFolder(t *testing.T) {
	r := runner(t, Options{Designs: &designs{}})
	unlock, err := lock.Acquire(r.opts.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Run(context.Background(), ""); !errors.Is(err, lock.ErrBusy) {
		t.Errorf("got %v", err)
	}
	unlock()
	if _, err := r.Run(context.Background(), ""); err != nil {
		t.Error(err)
	}
}

func TestStoppingIsPrompt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	dir := t.TempDir()
	f, _ := os.Create(filepath.Join(dir, "a"))
	defer f.Close()
	w, err := newWriter(ctx, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "src")
	os.WriteFile(src, make([]byte, 1<<20), 0o600)
	cancel()
	if err := w.addFile(src, "x"); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	if _, err := w.addTree(dir, "x"); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

func TestLinksAreNotFollowed(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(secret, []byte("TOP SECRET"), 0o600)
	r := runner(t, Options{Designs: &designs{}})
	name := "penpot-20261101T030000Z.tar.gz"
	if err := os.Symlink(secret, filepath.Join(r.dir, name)); err != nil {
		t.Skip("links are not available here")
	}
	if f, err := r.Open(name); err == nil {
		f.Close()
		t.Error("a link was served")
	}
	assets := t.TempDir()
	os.Symlink(secret, filepath.Join(assets, "link"))
	os.WriteFile(filepath.Join(assets, "real"), []byte("x"), 0o600)
	f, _ := os.Create(filepath.Join(t.TempDir(), "a"))
	defer f.Close()
	w, _ := newWriter(context.Background(), f, nil)
	if n, err := w.addTree(assets, "assets"); n != 1 || err != nil {
		t.Errorf("%d %v", n, err)
	}
}

// TestSFTPServerThatGoesSilent accepts a login and then never answers.
func TestSFTPServerThatGoesSilent(t *testing.T) {
	aliveEvery, aliveWait = 50*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { aliveEvery, aliveWait = 15*time.Second, time.Minute })
	s, _ := target(t)
	signer, private := newKey(t)
	host, _ := newKey(t)
	config := &ssh.ServerConfig{PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) { return nil, nil }}
	config.AddHostKey(host)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		ssh.NewServerConn(conn, config) // And nothing after that.
		time.Sleep(time.Minute)
	}()
	_ = signer
	s.Host, s.Port, _ = net.SplitHostPort(l.Addr().String())
	s.Key = private
	trust(t, s, l.Addr().String(), host.PublicKey())
	done := make(chan error, 1)
	go func() { done <- s.Store(context.Background(), files(archive(t, "penpot-20261101T030000Z.tar.gz.age"))) }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("expected an error")
		}
	case <-time.After(20 * time.Second):
		t.Error("still waiting")
	}
}

// fakeS3 is the part of S3 that uploads and retention use.
type fakeS3 struct {
	mu      sync.Mutex
	objects map[string]string
	headers map[string]http.Header
	deny    bool
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := strings.TrimPrefix(r.URL.Path, "/bucket/")
	switch {
	case !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=key/"):
		w.WriteHeader(http.StatusForbidden)
	case r.Method == http.MethodPut && f.deny:
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, "<Error><Code>AccessDenied</Code><Message>not entitled</Message></Error>")
	case r.Method == http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		f.objects[key], f.headers[key] = string(body), r.Header.Clone()
		w.Header().Set("ETag", `"x"`)
	case r.Method == http.MethodDelete:
		delete(f.objects, key)
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodGet && r.URL.Query().Get("list-type") == "2":
		var keys []string
		for k := range f.objects {
			if strings.HasPrefix(k, r.URL.Query().Get("prefix")) {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		io.WriteString(w, "<ListBucketResult><IsTruncated>false</IsTruncated>")
		for _, k := range keys {
			fmt.Fprintf(w, "<Contents><Key>%s</Key><Size>1</Size></Contents>", k)
		}
		io.WriteString(w, "</ListBucketResult>")
	default:
		w.WriteHeader(http.StatusNotImplemented)
	}
}

func bucket(t *testing.T) (*S3, *fakeS3) {
	t.Helper()
	f := &fakeS3{objects: map[string]string{}, headers: map[string]http.Header{}}
	server := httptest.NewTLSServer(f)
	t.Cleanup(server.Close)
	return &S3{Endpoint: strings.TrimPrefix(server.URL, "https://"), Region: "us-west-004", Bucket: "bucket", Prefix: "penpot", AccessKey: "key", SecretKey: "secret", transport: server.Client().Transport, now: func() time.Time { return noon.AddDate(0, 0, 10) }}, f
}

func TestS3NeverDeletesByDefault(t *testing.T) {
	s, f := bucket(t)
	for day := 1; day <= 5; day++ {
		if err := s.Store(context.Background(), files(archive(t, fmt.Sprintf("penpot-2026110%dT030000Z.tar.gz.age", day)))); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.objects) != 10 || f.objects["penpot/penpot-20261103T030000Z.tar.gz.age"] != "archive penpot-20261103T030000Z.tar.gz.age" {
		t.Errorf("%v", f.objects)
	}
	if h := f.headers["penpot/penpot-20261103T030000Z.tar.gz.age"]; h.Get("Content-Md5") == "" || h.Get("X-Amz-Object-Lock-Mode") != "" {
		t.Errorf("%v", h)
	}
}

func TestS3LockAndRetention(t *testing.T) {
	s, f := bucket(t)
	s.Keep, s.LockDays = 2, 30
	f.objects["penpot/mine.txt"] = "keep"
	f.objects["other/penpot-20200101T030000Z.tar.gz"] = "keep"
	for day := 1; day <= 4; day++ {
		if err := s.Store(context.Background(), files(archive(t, fmt.Sprintf("penpot-2026110%dT030000Z.tar.gz.age", day)))); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.objects) != 6 || f.objects["penpot/mine.txt"] == "" || f.objects["penpot/penpot-20261104T030000Z.tar.gz.age"] == "" {
		t.Errorf("%v", f.objects)
	}
	h := f.headers["penpot/penpot-20261104T030000Z.tar.gz.age"]
	if h.Get("X-Amz-Object-Lock-Mode") != "COMPLIANCE" || !strings.HasPrefix(h.Get("X-Amz-Object-Lock-Retain-Until-Date"), "2026-12-11") {
		t.Errorf("%v", h)
	}
}

func TestS3ReportsRefusal(t *testing.T) {
	s, f := bucket(t)
	f.deny = true
	err := s.Store(context.Background(), files(archive(t, "penpot-20261101T030000Z.tar.gz.age")))
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("got %v", err)
	}
}
