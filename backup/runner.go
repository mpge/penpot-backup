package backup

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/mpge/penpot-git/gitsync"
	"github.com/mpge/penpot-git/lock"
	"github.com/mpge/penpot-git/penpot"
)

const (
	workPrefix  = ".work-"
	destTimeout = time.Hour
	maxDesigns  = 20 << 30 // All exported designs together.
)

// Destination stores a finished archive and its sidecars somewhere else.
type Destination interface {
	Name() string
	Store(ctx context.Context, files []string) error
}

// Options configures a Runner. Leave a source empty to skip it.
type Options struct {
	DataDir    string
	Keep       int // Days of local archives.
	Recipients []age.Recipient
	SigningKey ed25519.PrivateKey
	PenpotURL  string

	Designs   gitsync.Source
	Database  *Database
	AssetsDir string

	Git    *gitsync.Options
	Remote []Destination
}

// Runner makes backups.
type Runner struct {
	opts Options
	dir  string
	now  func() time.Time
}

// New checks the options and returns a Runner.
func New(o Options) (*Runner, error) {
	if o.Designs == nil && o.Database == nil && o.AssetsDir == "" {
		return nil, errors.New("nothing to back up; set a Penpot token, a database or an assets folder")
	}
	if o.AssetsDir != "" && o.Database == nil {
		return nil, errors.New("an assets folder is only useful together with the database")
	}
	if o.Keep < 1 {
		return nil, errors.New("keep at least one backup")
	}
	if o.Git != nil && o.Designs == nil {
		return nil, errors.New("the Git destination needs a Penpot token")
	}
	dir := filepath.Join(o.DataDir, "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Runner{opts: o, dir: dir, now: time.Now}, nil
}

type manifest struct {
	Created  time.Time    `json:"created"`
	Penpot   string       `json:"penpot"`
	Database bool         `json:"database"`
	Assets   int          `json:"assets"`
	Designs  []designFile `json:"designs"`
	Failed   []string     `json:"failed,omitempty"`
}

type designFile struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Project string `json:"project"`
	Team    string `json:"team"`
	Path    string `json:"path"`
}

// Clean removes what a killed run left behind, which is not encrypted.
func (r *Runner) Clean() error {
	unlock, err := lock.Acquire(r.opts.DataDir)
	if err != nil {
		return err
	}
	defer unlock()
	return r.clean()
}

func (r *Runner) clean() error {
	left, err := filepath.Glob(filepath.Join(r.opts.DataDir, workPrefix+"*"))
	for _, p := range left {
		err = errors.Join(err, os.RemoveAll(p))
	}
	return err
}

// Run makes one archive and sends it to every destination. A design or
// destination that fails does not stop the rest, but is reported as an error.
func (r *Runner) Run(ctx context.Context, message string) (string, error) {
	unlock, err := lock.Acquire(r.opts.DataDir)
	if err != nil {
		return "", err
	}
	defer unlock()
	if err := r.clean(); err != nil {
		return "", err
	}
	work, err := os.MkdirTemp(r.opts.DataDir, workPrefix)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)

	m := manifest{Created: r.now().UTC().Truncate(time.Second), Penpot: r.opts.PenpotURL, Designs: []designFile{}}
	// The database goes first: anything it mentions is still in the assets folder.
	dump := filepath.Join(work, "database.dump")
	if r.opts.Database != nil {
		if err := r.opts.Database.Dump(ctx, dump); err != nil {
			return "", err
		}
		m.Database = true
	}
	var errs []error
	var cache *cachedSource
	if r.opts.Designs != nil {
		cache, err = fetch(ctx, r.opts.Designs, filepath.Join(work, "designs"))
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("designs: %w", err))
		}
		if cache != nil {
			m.Designs, m.Failed = cache.index(), cache.failed()
		}
		if len(m.Designs) == 0 && r.opts.Database == nil && err != nil {
			return "", err
		}
	}
	name, size, err := r.write(ctx, work, dump, cache, &m)
	if err != nil {
		return "", err
	}

	done := []string{fmt.Sprintf("%s, %s", name, humanSize(size))}
	files := r.stored(name)
	for _, d := range r.opts.Remote {
		if err := store(ctx, d, files); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", d.Name(), err))
			continue
		}
		done = append(done, "Sent to "+d.Name())
	}
	if r.opts.Git != nil && cache != nil {
		res, err := r.sync(ctx, cache, message)
		if err != nil {
			errs = append(errs, fmt.Errorf("Git: %w", err))
		} else {
			done = append(done, "Git: "+res.String())
		}
	}
	if err := r.prune(name); err != nil {
		errs = append(errs, fmt.Errorf("removing old backups: %w", err))
	}
	if err := errors.Join(errs...); err != nil {
		return "", fmt.Errorf("%s was saved, but: %w", name, err)
	}
	return strings.Join(done, ". "), nil
}

func store(ctx context.Context, d Destination, files []string) error {
	ctx, cancel := context.WithTimeout(ctx, destTimeout)
	defer cancel()
	return d.Store(ctx, files)
}

func (r *Runner) sync(ctx context.Context, src gitsync.Source, message string) (gitsync.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, destTimeout)
	defer cancel()
	s, err := gitsync.New(src, *r.opts.Git)
	if err != nil {
		return gitsync.Result{}, err
	}
	return s.Sync(ctx, message)
}

// stored lists an archive and the sidecars it has.
func (r *Runner) stored(name string) []string {
	files := []string{filepath.Join(r.dir, name)}
	for _, ext := range sidecars {
		if p := files[0] + ext; fileExists(p) {
			files = append(files, p)
		}
	}
	return files
}

func fileExists(p string) bool {
	info, err := os.Lstat(p)
	return err == nil && info.Mode().IsRegular()
}

func (r *Runner) write(ctx context.Context, work, dump string, cache *cachedSource, m *manifest) (string, int64, error) {
	name := "penpot-" + m.Created.Format("20060102T150405Z") + ".tar.gz"
	if len(r.opts.Recipients) > 0 {
		name += ".age"
	}
	final := filepath.Join(r.dir, name)
	if _, err := os.Lstat(final); !errors.Is(err, fs.ErrNotExist) {
		return "", 0, fmt.Errorf("%s already exists", name)
	}
	partial := filepath.Join(work, "archive")
	f, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	w, err := newWriter(ctx, f, r.opts.Recipients)
	if err != nil {
		return "", 0, err
	}
	if m.Database {
		if err := w.addFile(dump, "database.dump"); err != nil {
			return "", 0, err
		}
	}
	if r.opts.AssetsDir != "" {
		if m.Assets, err = w.addTree(r.opts.AssetsDir, "assets"); err != nil {
			return "", 0, fmt.Errorf("assets: %w", err)
		}
	}
	for _, d := range m.Designs {
		if err := w.addFile(cache.path(d.ID), d.Path); err != nil {
			return "", 0, err
		}
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", 0, err
	}
	if err := w.addBytes("backup.json", raw); err != nil {
		return "", 0, err
	}
	sum, err := w.close()
	if err != nil {
		return "", 0, err
	}
	if stored, err := checksum(partial); err != nil || stored != sum {
		return "", 0, errors.Join(errors.New("the archive on disk does not match what was written"), err)
	}
	info, err := os.Stat(partial)
	if err != nil {
		return "", 0, err
	}
	if err := os.WriteFile(final+".sha256", []byte(sum+"  "+name+"\n"), 0o600); err != nil {
		return "", 0, err
	}
	if r.opts.SigningKey != nil {
		sig := base64.StdEncoding.EncodeToString(ed25519.Sign(r.opts.SigningKey, signedText(name, sum)))
		if err := os.WriteFile(final+".sig", []byte(sig+"\n"), 0o600); err != nil {
			return "", 0, err
		}
	}
	return name, info.Size(), os.Rename(partial, final)
}

// Archive is a stored backup.
type Archive struct {
	Name string
	Size int64
	Time time.Time
}

// Archives lists the local backups, newest first.
func (r *Runner) Archives() ([]Archive, error) {
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		return nil, err
	}
	var out []Archive
	for _, e := range entries {
		t, err := archiveTime(e.Name())
		if err != nil || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, Archive{Name: e.Name(), Size: info.Size(), Time: t})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// Open opens a local backup by name, and nothing else.
func (r *Runner) Open(name string) (*os.File, error) {
	all, err := r.Archives()
	if err != nil {
		return nil, err
	}
	for _, a := range all {
		if a.Name != name {
			continue
		}
		root, err := os.OpenRoot(r.dir)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		f, err := root.OpenFile(name, openFlags, 0)
		if err != nil {
			return nil, err
		}
		listed, err1 := root.Lstat(name)
		opened, err2 := f.Stat()
		if err := errors.Join(err1, err2); err != nil || !os.SameFile(listed, opened) || !opened.Mode().IsRegular() {
			f.Close()
			return nil, errors.Join(fs.ErrNotExist, err)
		}
		return f, nil
	}
	return nil, fs.ErrNotExist
}

func (r *Runner) prune(just string) error {
	all, err := r.Archives()
	if err != nil {
		return err
	}
	var names []string
	for _, a := range all {
		names = append(names, a.Name)
	}
	var errs []error
	for _, name := range expired(names, r.opts.Keep, r.now()) {
		if name == just {
			continue
		}
		for _, p := range r.stored(name) {
			errs = append(errs, os.Remove(p))
		}
	}
	return errors.Join(errs...)
}

// cachedSource exports each design once, for both the archive and Git.
type cachedSource struct {
	dir    string
	files  []penpot.File
	errors map[string]error
}

// fetch exports every design it can. The returned error names those it could
// not; the cache is nil only when there was no list to work from.
func fetch(ctx context.Context, src gitsync.Source, dir string) (*cachedSource, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	files, err := src.Files(ctx)
	if err != nil {
		return nil, err
	}
	c := &cachedSource{dir: dir, errors: map[string]error{}}
	var total int64
	var failures []error
	seen := map[string]bool{}
	for _, f := range files {
		if !validID.MatchString(f.ID) {
			return nil, fmt.Errorf("file %q has an unexpected id", f.Name)
		}
		if seen[f.ID] {
			continue
		}
		seen[f.ID] = true
		c.files = append(c.files, f)
		n, err := c.export(ctx, src, f.ID)
		total += n
		if err == nil && total > maxDesigns {
			total -= n
			err = errors.New("the designs are too large together")
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			os.Remove(c.path(f.ID))
			c.errors[f.ID] = err
			failures = append(failures, fmt.Errorf("%q: %w", f.Name, err))
		}
	}
	if len(failures) > 0 {
		return c, fmt.Errorf("%d of %d could not be exported: %w", len(failures), len(c.files), errors.Join(failures[:min(5, len(failures))]...))
	}
	return c, nil
}

func (c *cachedSource) export(ctx context.Context, src gitsync.Source, id string) (int64, error) {
	out, err := os.OpenFile(c.path(id), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	err = src.Export(ctx, id, out)
	info, serr := out.Stat()
	if err = errors.Join(err, serr, out.Close()); err != nil {
		return 0, err
	}
	return info.Size(), nil
}

var validID = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

func (c *cachedSource) path(id string) string { return filepath.Join(c.dir, id+".penpot") }

func (c *cachedSource) index() []designFile {
	out := make([]designFile, 0, len(c.files))
	for _, f := range c.files {
		if c.errors[f.ID] == nil {
			out = append(out, designFile{f.ID, f.Name, f.Project, f.Team, path.Join("designs", f.ID+".penpot")})
		}
	}
	return out
}

func (c *cachedSource) failed() []string {
	var out []string
	for _, f := range c.files {
		if c.errors[f.ID] != nil {
			out = append(out, f.ID)
		}
	}
	return out
}

func (c *cachedSource) Files(context.Context) ([]penpot.File, error) { return c.files, nil }

func (c *cachedSource) Export(_ context.Context, id string, dst *os.File) error {
	if err := c.errors[id]; err != nil {
		return err
	}
	src, err := os.Open(c.path(id))
	if err != nil {
		return err
	}
	defer src.Close()
	_, err = io.Copy(dst, src)
	return err
}

func humanSize(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	v, i := float64(n), 0
	for v >= 1000 && i < len(units)-1 {
		v, i = v/1000, i+1
	}
	if i == 0 || v >= 10 {
		return fmt.Sprintf("%.0f %s", v, units[i])
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}
