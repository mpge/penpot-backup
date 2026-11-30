package backup

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/mpge/penpot-git/gitsync"
	"github.com/mpge/penpot-git/penpot"
)

const id = "aaaaaaaa-0000-0000-0000-000000000001"

type designs struct {
	exports int
	err     error
}

func (d *designs) Files(context.Context) ([]penpot.File, error) {
	f := penpot.File{ID: id, Name: "Home", Project: "Site", Team: "Team"}
	return []penpot.File{f, f}, nil
}

func (d *designs) Export(_ context.Context, _ string, dst *os.File) error {
	d.exports++
	if d.err != nil {
		return d.err
	}
	zw := zip.NewWriter(dst)
	w, err := zw.Create("manifest.json")
	if err == nil {
		_, err = w.Write([]byte(`{"version":1}`))
	}
	return errors.Join(err, zw.Close())
}

type destination struct {
	got []string
	err error
}

func (d *destination) Name() string { return "test" }
func (d *destination) Store(_ context.Context, files []string) error {
	for _, f := range files {
		d.got = append(d.got, filepath.Base(f))
	}
	return d.err
}

func passphrase(t *testing.T) (age.Recipient, age.Identity) {
	t.Helper()
	r, err := age.NewScryptRecipient("a long enough passphrase")
	if err != nil {
		t.Fatal(err)
	}
	r.SetWorkFactor(10)
	i, err := age.NewScryptIdentity("a long enough passphrase")
	if err != nil {
		t.Fatal(err)
	}
	return r, i
}

func runner(t *testing.T, o Options) *Runner {
	t.Helper()
	if o.DataDir == "" {
		o.DataDir = t.TempDir()
	}
	if o.Keep == 0 {
		o.Keep = 3
	}
	r, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestBackupRoundTrip(t *testing.T) {
	recipient, identity := passphrase(t)
	src := &designs{}
	r := runner(t, Options{Designs: src, Recipients: []age.Recipient{recipient}, PenpotURL: "https://p.example"})
	summary, err := r.Run(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	all, err := r.Archives()
	if err != nil || len(all) != 1 || !strings.HasSuffix(all[0].Name, ".tar.gz.age") || !strings.Contains(summary, all[0].Name) {
		t.Fatalf("%v %v %q", all, err, summary)
	}
	if src.exports != 1 {
		t.Errorf("exported %d times", src.exports)
	}
	file := filepath.Join(r.dir, all[0].Name)
	raw, _ := os.ReadFile(file)
	if strings.Contains(string(raw), "manifest") || strings.Contains(string(raw), "Home") {
		t.Error("the archive is readable")
	}
	sum, _ := os.ReadFile(file + ".sha256")
	if want, _ := checksum(file); !strings.HasPrefix(string(sum), want) {
		t.Error("the checksum does not match")
	}
	out := filepath.Join(t.TempDir(), "out")
	if err := Extract(file, out, ExtractOptions{Identities: []age.Identity{identity}}); err != nil {
		t.Fatal(err)
	}
	var m manifest
	body, _ := os.ReadFile(filepath.Join(out, "backup.json"))
	if err := json.Unmarshal(body, &m); err != nil || len(m.Designs) != 1 || m.Designs[0].Name != "Home" || m.Database {
		t.Fatalf("%s %v", body, err)
	}
	zr, err := zip.OpenReader(filepath.Join(out, filepath.FromSlash(m.Designs[0].Path)))
	if err != nil {
		t.Fatal(err)
	}
	zr.Close()
	if entries, _ := filepath.Glob(filepath.Join(r.opts.DataDir, ".work-*")); len(entries) != 0 {
		t.Errorf("left %v behind", entries)
	}
}

func TestDamagedOrWrongKeyIsRefused(t *testing.T) {
	recipient, identity := passphrase(t)
	r := runner(t, Options{Designs: &designs{}, Recipients: []age.Recipient{recipient}})
	if _, err := r.Run(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	all, _ := r.Archives()
	file := filepath.Join(r.dir, all[0].Name)
	wrong, _ := age.NewScryptIdentity("another long passphrase")
	for name, ids := range map[string][]age.Identity{"wrong": {wrong}, "none": nil} {
		if err := Extract(file, filepath.Join(t.TempDir(), "o"), ExtractOptions{Identities: ids}); err == nil {
			t.Errorf("%s key was accepted", name)
		}
	}
	raw, _ := os.ReadFile(file)
	for name, body := range map[string][]byte{"cut": raw[:len(raw)-5], "changed": append(append([]byte{}, raw[:len(raw)-5]...), 'x', raw[len(raw)-4], raw[len(raw)-3], raw[len(raw)-2], raw[len(raw)-1])} {
		bad := filepath.Join(t.TempDir(), all[0].Name)
		os.WriteFile(bad, body, 0o600)
		if err := Extract(bad, filepath.Join(t.TempDir(), "o"), ExtractOptions{Identities: []age.Identity{identity}}); err == nil {
			t.Errorf("a %s archive was accepted", name)
		}
	}
}

func TestFailedExportSavesNothing(t *testing.T) {
	r := runner(t, Options{Designs: &designs{err: errors.New("boom")}})
	if _, err := r.Run(context.Background(), ""); err == nil {
		t.Fatal("expected an error")
	}
	if all, _ := r.Archives(); len(all) != 0 {
		t.Errorf("saved %v", all)
	}
}

func TestFailingDestinationDoesNotStopOthers(t *testing.T) {
	bad, good := &destination{err: errors.New("offline")}, &destination{}
	r := runner(t, Options{Designs: &designs{}, Remote: []Destination{bad, good}})
	_, err := r.Run(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "offline") || !strings.Contains(err.Error(), "was saved") {
		t.Fatalf("got %v", err)
	}
	if len(good.got) != 2 {
		t.Error("the working destination was skipped")
	}
}

func TestKeepsNewest(t *testing.T) {
	r := runner(t, Options{Designs: &designs{}, Keep: 2})
	start := time.Date(2026, 11, 1, 3, 0, 0, 0, time.UTC)
	for i := range 4 {
		r.now = func() time.Time { return start.AddDate(0, 0, i) }
		if _, err := r.Run(context.Background(), ""); err != nil {
			t.Fatal(err)
		}
	}
	all, _ := r.Archives()
	if len(all) != 2 || all[0].Name != "penpot-20261104T030000Z.tar.gz" || all[1].Name != "penpot-20261103T030000Z.tar.gz" {
		t.Fatalf("%v", all)
	}
	if left, _ := os.ReadDir(r.dir); len(left) != 4 {
		t.Errorf("%d files left, want 2 archives and 2 checksums", len(left))
	}
}

func TestNeverReplacesABackup(t *testing.T) {
	r := runner(t, Options{Designs: &designs{}})
	r.now = func() time.Time { return time.Date(2026, 11, 1, 3, 0, 0, 0, time.UTC) }
	if _, err := r.Run(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Run(context.Background(), ""); err == nil {
		t.Fatal("replaced a backup with the same name")
	}
}

func TestOpenOnlyServesBackups(t *testing.T) {
	r := runner(t, Options{Designs: &designs{}})
	os.WriteFile(filepath.Join(r.opts.DataDir, "secret"), []byte("x"), 0o600)
	for _, name := range []string{"../secret", "secret", "penpot-20261101T030000Z.tar.gz.sha256", "", "penpot-20261101T030000Z.tar.gz/../../secret"} {
		if f, err := r.Open(name); err == nil {
			f.Close()
			t.Errorf("opened %q", name)
		}
	}
}

func TestSyncsToGitFromTheSameExport(t *testing.T) {
	remote := filepath.Join(t.TempDir(), "r.git")
	if out, err := exec.Command("git", "init", "--bare", "-b", "main", remote).CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	src, data := &designs{}, t.TempDir()
	r := runner(t, Options{DataDir: data, Designs: src, Git: &gitsync.Options{Remote: remote, Dir: filepath.Join(data, "repository")}})
	summary, err := r.Run(context.Background(), "First")
	if err != nil || !strings.Contains(summary, "Git: 1 file, commit") || src.exports != 1 {
		t.Fatalf("%q %v, %d exports", summary, err, src.exports)
	}
}

func TestExtractRefusesUnsafeEntries(t *testing.T) {
	for _, h := range []tar.Header{{Name: "../x", Typeflag: tar.TypeReg}, {Name: "/x", Typeflag: tar.TypeReg}, {Name: `a\b`, Typeflag: tar.TypeReg}, {Name: "l", Linkname: "/etc/passwd", Typeflag: tar.TypeSymlink}} {
		file := filepath.Join(t.TempDir(), "penpot-20261101T030000Z.tar.gz")
		f, _ := os.Create(file)
		zw := gzip.NewWriter(f)
		tw := tar.NewWriter(zw)
		tw.WriteHeader(&h)
		tw.Close()
		zw.Close()
		f.Close()
		if err := Extract(file, filepath.Join(t.TempDir(), "o"), ExtractOptions{AllowPlaintext: true}); err == nil {
			t.Errorf("accepted %+v", h)
		}
	}
}

func TestNewRefusesBadOptions(t *testing.T) {
	for _, o := range []Options{{Keep: 1}, {Keep: 0, Designs: &designs{}}, {Keep: 1, AssetsDir: "x", Designs: &designs{}}, {Keep: 1, Database: &Database{}, Git: &gitsync.Options{}}} {
		o.DataDir = t.TempDir()
		if _, err := New(o); err == nil {
			t.Errorf("accepted %+v", o)
		}
	}
}
