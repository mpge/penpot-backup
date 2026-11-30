// Command penpot-backup backs up a Penpot instance.
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path"
	"strings"
	"syscall"
	"time"

	"filippo.io/age"
	"github.com/mpge/penpot-backup/backup"
	"github.com/mpge/penpot-git/config"
	"github.com/mpge/penpot-git/gitsync"
	"github.com/mpge/penpot-git/panel"
	"github.com/mpge/penpot-git/penpot"
)

const usage = `penpot-backup backs up a Penpot instance.

  penpot-backup run                       back up once
  penpot-backup serve                     run on a schedule, with the Penpot panel
  penpot-backup list                      show local backups
  penpot-backup extract <file> <folder>   check, decrypt and unpack a backup
  penpot-backup keygen <file>             make a key that signs archives

Settings come from the environment. See docs/configuration.md.
`

func main() {
	if gitsync.Askpass() {
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "penpot-backup:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 3 && args[0] == "extract" {
		return extract(args[1], args[2])
	}
	if len(args) == 2 && args[0] == "keygen" {
		return keygen(args[1])
	}
	if len(args) != 1 {
		fmt.Print(usage)
		return nil
	}
	if args[0] != "run" && args[0] != "serve" && args[0] != "list" {
		fmt.Print(usage)
		return errors.New("unknown command")
	}
	opts, err := options()
	if err != nil {
		return err
	}
	runner, err := backup.New(opts)
	if err != nil {
		return err
	}
	switch args[0] {
	case "run":
		ctx, cancel := context.WithTimeout(ctx, maxRun)
		defer cancel()
		summary, err := runner.Run(ctx, "")
		if err == nil {
			fmt.Println(summary)
		}
		return err
	case "list":
		all, err := runner.Archives()
		for _, a := range all {
			fmt.Printf("%s  %d\n", a.Name, a.Size)
		}
		return err
	}
	if err := runner.Clean(); err != nil {
		return err
	}
	return serve(ctx, runner, opts)
}

const maxRun = 4 * time.Hour

func extract(archive, dir string) error {
	var o backup.ExtractOptions
	var err error
	if o.Identities, err = identities(); err != nil {
		return err
	}
	if o.AllowPlaintext, err = config.Bool("ALLOW_UNENCRYPTED"); err != nil {
		return err
	}
	if key := config.Get("VERIFY_KEY", ""); key != "" {
		raw, err := base64.StdEncoding.DecodeString(key)
		if err != nil || len(raw) != ed25519.PublicKeySize {
			return errors.New("VERIFY_KEY is not a key made by keygen")
		}
		o.VerifyKey = raw
	} else {
		fmt.Fprintln(os.Stderr, "VERIFY_KEY is not set, so this does not check who made the archive.")
	}
	return backup.Extract(archive, dir, o)
}

func keygen(file string) error {
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(base64.StdEncoding.EncodeToString(private.Seed()) + "\n")
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	fmt.Println("Set SIGNING_KEY_FILE to this file on the server.")
	fmt.Println("Keep this public key somewhere else, and set it when you restore:")
	fmt.Println("VERIFY_KEY=" + base64.StdEncoding.EncodeToString(public))
	return nil
}

func signingKey() (ed25519.PrivateKey, error) {
	text, err := config.Secret("SIGNING_KEY")
	if err != nil || text == "" {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(text)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("SIGNING_KEY_FILE is not a key made by keygen")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func options() (backup.Options, error) {
	o := backup.Options{DataDir: config.Get("DATA_DIR", "data"), AssetsDir: config.Get("ASSETS_DIR", "")}
	var err error
	if o.PenpotURL, err = config.Required("PENPOT_URL"); err != nil {
		return o, err
	}
	if o.Keep, err = config.Int("KEEP", 14, 1); err != nil {
		return o, err
	}
	if o.Recipients, err = recipients(); err != nil {
		return o, err
	}
	if o.SigningKey, err = signingKey(); err != nil {
		return o, err
	}
	token, err := config.Secret("PENPOT_TOKEN")
	if err != nil {
		return o, err
	}
	if token != "" {
		client, err := penpot.New(o.PenpotURL, token)
		if err != nil {
			return o, err
		}
		o.Designs = client
	}
	if host := config.Get("DB_HOST", ""); host != "" {
		password, err := config.RequiredSecret("DB_PASSWORD")
		if err != nil {
			return o, err
		}
		o.Database = &backup.Database{Host: host, Port: config.Get("DB_PORT", "5432"), Name: config.Get("DB_NAME", "penpot"), User: config.Get("DB_USER", "penpot"), Password: password}
	}
	if config.Get("GIT_REMOTE", "") != "" {
		git, err := config.Git(o.DataDir)
		if err != nil {
			return o, err
		}
		git.Author = config.Get("GIT_AUTHOR_NAME", "penpot-backup")
		git.Email = config.Get("GIT_AUTHOR_EMAIL", "penpot-backup@localhost")
		o.Git = &git
	}
	if host := config.Get("SFTP_HOST", ""); host != "" {
		dest, err := sftpDestination(host, o.Keep)
		if err != nil {
			return o, err
		}
		o.Remote = append(o.Remote, dest)
	}
	if bucket := config.Get("S3_BUCKET", ""); bucket != "" {
		dest, err := s3Destination(bucket)
		if err != nil {
			return o, err
		}
		o.Remote = append(o.Remote, dest)
	}
	return o, nil
}

func s3Destination(bucket string) (*backup.S3, error) {
	d := &backup.S3{Bucket: bucket, Region: config.Get("S3_REGION", ""), Prefix: strings.Trim(config.Get("S3_PREFIX", ""), "/")}
	var err error
	if d.Endpoint, err = config.Required("S3_ENDPOINT"); err != nil {
		return nil, err
	}
	if strings.ContainsAny(d.Endpoint, "/@?#") {
		return nil, errors.New("S3_ENDPOINT is a host name only, such as s3.us-west-004.backblazeb2.com; https is always used")
	}
	if d.AccessKey, err = config.Required("S3_ACCESS_KEY_ID"); err != nil {
		return nil, err
	}
	if d.SecretKey, err = config.RequiredSecret("S3_SECRET_KEY"); err != nil {
		return nil, err
	}
	if d.Keep, err = config.Int("S3_KEEP", 0, 0); err != nil {
		return nil, err
	}
	if d.LockDays, err = config.Int("S3_LOCK_DAYS", 0, 0); err != nil {
		return nil, err
	}
	return d, nil
}

func sftpDestination(host string, keep int) (*backup.SFTP, error) {
	d := &backup.SFTP{Host: host, Port: config.Get("SFTP_PORT", "22"), Dir: config.Get("SFTP_DIR", "penpot-backups")}
	var err error
	if d.User, err = config.Required("SFTP_USER"); err != nil {
		return nil, err
	}
	if d.KnownHosts, err = config.Required("SFTP_KNOWN_HOSTS_FILE"); err != nil {
		return nil, err
	}
	if d.Password, err = config.Secret("SFTP_PASSWORD"); err != nil {
		return nil, err
	}
	key, err := config.Secret("SFTP_KEY")
	if err != nil {
		return nil, err
	}
	if key != "" {
		d.Key = []byte(key + "\n")
	}
	if d.Password == "" && key == "" {
		return nil, errors.New("set SFTP_KEY_FILE or SFTP_PASSWORD_FILE")
	}
	if d.Keep, err = config.Int("SFTP_KEEP", keep, 1); err != nil {
		return nil, err
	}
	return d, nil
}

// recipients decides who can open the archives.
func recipients() ([]age.Recipient, error) {
	plain, err := config.Bool("ALLOW_UNENCRYPTED")
	if err != nil {
		return nil, err
	}
	passphrase, err := config.Secret("BACKUP_PASSPHRASE")
	if err != nil {
		return nil, err
	}
	public := config.Get("AGE_RECIPIENT", "")
	switch {
	case passphrase != "" && public != "":
		return nil, errors.New("set AGE_RECIPIENT or BACKUP_PASSPHRASE_FILE, not both")
	case public != "":
		return age.ParseRecipients(strings.NewReader(public))
	case passphrase != "":
		if len(passphrase) < panel.MinPassword {
			return nil, fmt.Errorf("the backup passphrase needs at least %d characters", panel.MinPassword)
		}
		r, err := age.NewScryptRecipient(passphrase)
		if err != nil {
			return nil, err
		}
		return []age.Recipient{r}, nil
	case plain:
		return nil, nil
	}
	return nil, errors.New("set AGE_RECIPIENT or BACKUP_PASSPHRASE_FILE to encrypt backups, or ALLOW_UNENCRYPTED=true")
}

func identities() ([]age.Identity, error) {
	passphrase, err := config.Secret("BACKUP_PASSPHRASE")
	if err != nil {
		return nil, err
	}
	if passphrase != "" {
		id, err := age.NewScryptIdentity(passphrase)
		if err != nil {
			return nil, err
		}
		return []age.Identity{id}, nil
	}
	if file := config.Get("AGE_IDENTITY_FILE", ""); file != "" {
		f, err := os.Open(file)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return age.ParseIdentities(f)
	}
	return nil, nil
}

func serve(ctx context.Context, runner *backup.Runner, opts backup.Options) error {
	password, err := config.RequiredSecret("PANEL_PASSWORD")
	if err != nil {
		return err
	}
	public, err := config.Required("PANEL_URL")
	if err != nil {
		return err
	}
	schedule, err := panel.ParseSchedule(config.Get("SCHEDULE", "03:00"))
	if err != nil {
		return err
	}
	proxies, err := panel.ParseProxies(config.Get("TRUSTED_PROXIES", ""))
	if err != nil {
		return err
	}
	server, err := panel.New(panel.Options{
		Name:           "Penpot Backup",
		Description:    "Back up your whole Penpot instance.",
		Action:         "Back up now",
		Message:        opts.Git != nil,
		HistoryName:    "Backups on this server",
		PublicURL:      public,
		PenpotURL:      opts.PenpotURL,
		Password:       password,
		TrustedProxies: proxies,
		MaxRun:         maxRun,
		MinInterval:    10 * time.Minute,
		Schedule:       schedule,
		Run:            runner.Run,
		History: func(context.Context) ([]panel.Item, error) {
			all, err := runner.Archives()
			if err != nil {
				return nil, err
			}
			items := make([]panel.Item, len(all))
			for i, a := range all {
				detail := "not encrypted"
				if path.Ext(a.Name) == ".age" {
					detail = "encrypted"
				}
				items[i] = panel.Item{ID: a.Name, Title: a.Name, Detail: detail, Time: a.Time, Size: a.Size, Download: true}
			}
			return items, nil
		},
		Open: func(_ context.Context, id string) (panel.Download, error) {
			f, err := runner.Open(id)
			if err != nil {
				return panel.Download{}, err
			}
			info, err := f.Stat()
			if err != nil {
				f.Close()
				return panel.Download{}, err
			}
			return panel.Download{Name: id, Time: info.ModTime(), Content: f}, nil
		},
	})
	if err != nil {
		return err
	}
	return server.Listen(ctx, config.Get("LISTEN", ":8090"))
}
