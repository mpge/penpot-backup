package backup

import (
	"context"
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
	"github.com/mpge/penpot-git/penpot"
)

var archiveName = regexp.MustCompile(`^penpot-\d{8}T\d{6}Z\.tar\.gz(\.age)?$`)

// Destination stores a finished archive somewhere else.
type Destination interface {
	Name() string
	Store(ctx context.Context, archive string) error
}

// Options configures a Runner. Leave a source empty to skip it.
type Options struct {
	DataDir    string
	Keep       int
	Recipients []age.Recipient
	PenpotURL  string

	Designs   gitsync.Source
	Database  *Database
	AssetsDir string

	Git    *gitsync.Options
	Remote []Destination
}

// Runner makes backups. Run must not be called concurrently.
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
}

type designFile struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Project string `json:"project"`
	Team    string `json:"team"`
	Path    string `json:"path"`
}

// Run makes one archive and sends it to every destination. A failing
// destination does not stop the others.
func (r *Runner) Run(ctx context.Context, message string) (string, error) {
	work, err := os.MkdirTemp(r.opts.DataDir, ".work-")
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
	var cache *cachedSource
	if r.opts.Designs != nil {
		if cache, err = fetch(ctx, r.opts.Designs, filepath.Join(work, "designs")); err != nil {
			return "", err
		}
		m.Designs = cache.index()
	}
	name, size, err := r.write(work, dump, cache, &m)
	if err != nil {
		return "", err
	}

	done := []string{fmt.Sprintf("%s, %s", name, humanSize(size))}
	var errs []error
	if err := r.prune(); err != nil {
		errs = append(errs, fmt.Errorf("removing old backups: %w", err))
	}
	for _, d := range r.opts.Remote {
		if err := d.Store(ctx, filepath.Join(r.dir, name)); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", d.Name(), err))
			continue
		}
		done = append(done, "Sent to "+d.Name())
	}
	if r.opts.Git != nil {
		if res, err := r.sync(ctx, cache, message); err != nil {
			errs = append(errs, fmt.Errorf("Git: %w", err))
		} else {
			done = append(done, "Git: "+res.String())
		}
	}
	summary := strings.Join(done, ". ")
	if err := errors.Join(errs...); err != nil {
		return "", fmt.Errorf("the backup %s was saved, but: %w", name, err)
	}
	return summary, nil
}

func (r *Runner) sync(ctx context.Context, src gitsync.Source, message string) (gitsync.Result, error) {
	s, err := gitsync.New(src, *r.opts.Git)
	if err != nil {
		return gitsync.Result{}, err
	}
	return s.Sync(ctx, message)
}

func (r *Runner) write(work, dump string, cache *cachedSource, m *manifest) (string, int64, error) {
	name := "penpot-" + m.Created.Format("20060102T150405Z") + ".tar.gz"
	if len(r.opts.Recipients) > 0 {
		name += ".age"
	}
	final := filepath.Join(r.dir, name)
	partial := filepath.Join(work, "archive")
	f, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	w, err := newWriter(f, r.opts.Recipients)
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
	if cache != nil {
		for _, d := range m.Designs {
			if err := w.addFile(cache.path(d.ID), d.Path); err != nil {
				return "", 0, err
			}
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
	if _, err := os.Stat(final); err == nil {
		return "", 0, fmt.Errorf("%s already exists", name)
	}
	if err := os.Rename(partial, final); err != nil {
		return "", 0, err
	}
	return name, info.Size(), os.WriteFile(final+".sha256", []byte(sum+"  "+name+"\n"), 0o600)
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
		if !archiveName.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		t, err := time.Parse("penpot-20060102T150405Z", e.Name()[:len("penpot-20060102T150405Z")])
		if err != nil {
			continue
		}
		out = append(out, Archive{Name: e.Name(), Size: info.Size(), Time: t})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// Open opens a local backup by name.
func (r *Runner) Open(name string) (*os.File, error) {
	if !archiveName.MatchString(name) {
		return nil, fs.ErrNotExist
	}
	return os.Open(filepath.Join(r.dir, name))
}

func (r *Runner) prune() error {
	all, err := r.Archives()
	if err != nil || len(all) <= r.opts.Keep {
		return err
	}
	var errs []error
	for _, a := range all[r.opts.Keep:] {
		p := filepath.Join(r.dir, a.Name)
		errs = append(errs, os.Remove(p))
		if err := os.Remove(p + ".sha256"); !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// cachedSource exports each design once, for both the archive and Git.
type cachedSource struct {
	dir   string
	files []penpot.File
}

func fetch(ctx context.Context, src gitsync.Source, dir string) (*cachedSource, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	files, err := src.Files(ctx)
	if err != nil {
		return nil, err
	}
	c := &cachedSource{dir: dir}
	seen := map[string]bool{}
	for _, f := range files {
		if !validID.MatchString(f.ID) {
			return nil, fmt.Errorf("file %q has an unexpected id", f.Name)
		}
		if seen[f.ID] {
			continue
		}
		seen[f.ID] = true
		out, err := os.Create(c.path(f.ID))
		if err != nil {
			return nil, err
		}
		err = src.Export(ctx, f.ID, out)
		if err = errors.Join(err, out.Close()); err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name, err)
		}
		c.files = append(c.files, f)
	}
	return c, nil
}

var validID = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

func (c *cachedSource) path(id string) string { return filepath.Join(c.dir, id+".penpot") }

func (c *cachedSource) index() []designFile {
	out := make([]designFile, 0, len(c.files))
	for _, f := range c.files {
		out = append(out, designFile{f.ID, f.Name, f.Project, f.Team, path.Join("designs", f.ID+".penpot")})
	}
	return out
}

func (c *cachedSource) Files(context.Context) ([]penpot.File, error) { return c.files, nil }

func (c *cachedSource) Export(_ context.Context, id string, dst *os.File) error {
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
