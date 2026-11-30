// Package backup writes and reads encrypted archives of a Penpot instance.
package backup

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"filippo.io/age"
)

// writer builds one archive: a tar, compressed, then encrypted.
type writer struct {
	file    *os.File
	sum     func() string
	encrypt io.WriteCloser
	zip     *gzip.Writer
	tar     *tar.Writer
}

func newWriter(file *os.File, recipients []age.Recipient) (*writer, error) {
	h := sha256.New()
	w := &writer{file: file, sum: func() string { return hex.EncodeToString(h.Sum(nil)) }}
	out := io.MultiWriter(file, h)
	if len(recipients) > 0 {
		enc, err := age.Encrypt(out, recipients...)
		if err != nil {
			return nil, err
		}
		w.encrypt, out = enc, enc
	}
	w.zip = gzip.NewWriter(out)
	w.tar = tar.NewWriter(w.zip)
	return w, nil
}

// close finishes every layer and returns the checksum of the stored file.
func (w *writer) close() (string, error) {
	errs := []error{w.tar.Close(), w.zip.Close()}
	if w.encrypt != nil {
		errs = append(errs, w.encrypt.Close())
	}
	errs = append(errs, w.file.Sync(), w.file.Close())
	if err := errors.Join(errs...); err != nil {
		return "", err
	}
	return w.sum(), nil
}

func (w *writer) addBytes(name string, body []byte) error {
	err := w.tar.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(body)), ModTime: time.Now(), Typeflag: tar.TypeReg})
	if err == nil {
		_, err = w.tar.Write(body)
	}
	return err
}

func (w *writer) addFile(source, name string) error {
	src, err := os.Open(source)
	if err != nil {
		return err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", source)
	}
	if err := w.tar.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: info.Size(), ModTime: info.ModTime(), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	if _, err := io.CopyN(w.tar, src, info.Size()); err != nil {
		return fmt.Errorf("%s changed while it was read: %w", source, err)
	}
	return nil
}

// addTree adds every regular file below dir. Files Penpot removes during the
// backup are skipped, because the database dump was taken first.
func (w *writer) addTree(dir, prefix string) (int, error) {
	count := 0
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && p != dir {
				return nil
			}
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		err = w.addFile(p, path.Join(prefix, filepath.ToSlash(rel)))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		count++
		return err
	})
	return count, err
}

// Extract decrypts an archive and unpacks it into a new folder.
func Extract(archive, dir string, identities []age.Identity) (err error) {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	src, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer src.Close()
	var in io.Reader = src
	if strings.HasSuffix(archive, ".age") {
		if len(identities) == 0 {
			return errors.New("this archive is encrypted; set BACKUP_PASSPHRASE_FILE or AGE_IDENTITY_FILE")
		}
		if in, err = age.Decrypt(src, identities...); err != nil {
			return fmt.Errorf("could not decrypt: %w", err)
		}
	}
	zr, err := gzip.NewReader(in)
	if err != nil {
		return err
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg || !fs.ValidPath(h.Name) || strings.ContainsAny(h.Name, "\\:") {
			return fmt.Errorf("archive entry %q is not allowed", h.Name)
		}
		if err := extractFile(tr, filepath.Join(dir, filepath.FromSlash(h.Name))); err != nil {
			return err
		}
	}
	// Reading to the end checks the gzip checksum and the last encrypted block.
	if _, err := io.Copy(io.Discard, zr); err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, in)
	return err
}

func extractFile(src io.Reader, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, src)
	return errors.Join(err, out.Close())
}

func checksum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
