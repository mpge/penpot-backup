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
	pass := filepath.Join(filepath.Dir(target), ".pgpass")
	if err := os.WriteFile(pass, []byte("*:*:*:*:"+escapePass(d.Password)+"\n"), 0o600); err != nil {
		return err
	}
	defer os.Remove(pass)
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
	cmd.Env = append(os.Environ(), "PGPASSFILE="+pass, "PGCONNECT_TIMEOUT=15")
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
