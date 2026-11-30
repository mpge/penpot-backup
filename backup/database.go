package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Database is the PostgreSQL database behind Penpot.
type Database struct {
	Host     string
	Port     string
	Name     string
	User     string
	Password string
}

// Dump writes a custom-format dump and checks that it can be read back.
func (d *Database) Dump(ctx context.Context, target string) error {
	// In the system's temporary folder, which is memory in the Docker image, so
	// a crash does not leave the password on disk.
	dir, err := os.MkdirTemp("", "penpot-backup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	pass := filepath.Join(dir, "pgpass")
	if err := os.WriteFile(pass, []byte("*:*:*:*:"+escapePass(d.Password)+"\n"), 0o600); err != nil {
		return err
	}
	// Created first, so that pg_dump does not choose the permissions.
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		return err
	}
	if err := d.tool(ctx, pass, "pg_dump", "--format=custom", "--no-owner", "--no-privileges",
		"--no-password", "--lock-wait-timeout=60000", "--file="+target,
		"--host="+d.Host, "--port="+d.Port, "--username="+d.User, "--dbname="+d.Name); err != nil {
		return err
	}
	if info, err := os.Stat(target); err != nil || info.Size() == 0 {
		return errors.Join(errors.New("pg_dump wrote nothing"), err)
	}
	return d.tool(ctx, pass, "pg_restore", "--list", target)
}

func (d *Database) tool(ctx context.Context, pass, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 10 * time.Second
	cmd.Env = append(os.Environ(), "PGPASSFILE="+pass, "PGCONNECT_TIMEOUT=15",
		"PGOPTIONS=-c tcp_keepalives_idle=30 -c statement_timeout=3600000")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if len(detail) > 500 {
			detail = detail[:500]
		}
		return fmt.Errorf("%s: %w: %s", name, err, detail)
	}
	return nil
}

func escapePass(s string) string {
	return strings.NewReplacer(`\`, `\\`, `:`, `\:`).Replace(s)
}
