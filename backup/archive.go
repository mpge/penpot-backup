// Package backup writes and reads encrypted archives of a Penpot instance.
package backup

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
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

const ageHeader = "age-encryption.org/v1"

// writer builds one archive: a tar, compressed, then encrypted.
type writer struct {
	ctx     context.Context
	file    *os.File
	sum     func() string
	encrypt io.WriteCloser
	zip     *gzip.Writer
	tar     *tar.Writer
}

func newWriter(ctx context.Context, file *os.File, recipients []age.Recipient) (*writer, error) {
	h := sha256.New()
	w := &writer{ctx: ctx, file: file, sum: func() string { return hex.EncodeToString(h.Sum(nil)) }}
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
	return w.add(src, name)
}

func (w *writer) add(src *os.File, name string) error {
	info, err := src.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%q is not a regular file", name)
	}
	if err := w.tar.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: info.Size(), ModTime: info.ModTime(), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	if _, err := io.CopyN(w.tar, reader{w.ctx, src}, info.Size()); err != nil {
		return fmt.Errorf("%q changed while it was read: %w", name, err)
	}
	return nil
}

// reader stops when its context ends.
type reader struct {
	ctx context.Context
	src io.Reader
}

func (r reader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(p)
}

// addTree adds every regular file below dir, without following links out of
// it. Files Penpot removes during the backup are skipped, because the database
// dump was taken first.
func (w *writer) addTree(dir, prefix string) (int, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	count := 0
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if cerr := w.ctx.Err(); cerr != nil {
			return cerr
		}
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && p != "." {
				return nil
			}
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		src, err := root.OpenFile(filepath.FromSlash(p), openFlags, 0)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		defer src.Close()
		count++
		return w.add(src, path.Join(prefix, p))
	})
	return count, err
}

// signedText is what a signature covers: the name too, so that an old archive
// cannot be passed off as a newer one.
func signedText(name, sum string) []byte {
	return []byte("penpot-backup v1\n" + name + "\n" + sum + "\n")
}

// ExtractOptions says what an archive must prove before it is unpacked.
type ExtractOptions struct {
	Identities     []age.Identity
	AllowPlaintext bool
	VerifyKey      ed25519.PublicKey
}

// Extract checks, decrypts and unpacks an archive into a new folder. The
// folder is removed again if anything is wrong.
func Extract(archive, dir string, o ExtractOptions) (err error) {
	name := filepath.Base(archive)
	if !archiveName.MatchString(name) {
		return fmt.Errorf("%q is not an archive's original name", name)
	}
	src, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer src.Close()
	if o.VerifyKey != nil {
		if err := verify(src, archive, o.VerifyKey); err != nil {
			return err
		}
	}
	in := bufio.NewReader(src)
	// Decided by the contents: a name alone could hide a replaced archive.
	head, _ := in.Peek(len(ageHeader))
	var plain io.Reader = in
	switch {
	case string(head) == ageHeader:
		if len(o.Identities) == 0 {
			return errors.New("this archive is encrypted; set BACKUP_PASSPHRASE_FILE or AGE_IDENTITY_FILE")
		}
		if plain, err = age.Decrypt(in, o.Identities...); err != nil {
			return fmt.Errorf("could not decrypt: %w", err)
		}
	case len(o.Identities) > 0:
		return errors.New("this archive is not encrypted, but a key is set, so it may have been replaced")
	case !o.AllowPlaintext:
		return errors.New("this archive is not encrypted; set ALLOW_UNENCRYPTED=true if it should not be")
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(dir))
		}
	}()
	if err := unpack(plain, dir); err != nil {
		return err
	}
	return checkCreated(name, filepath.Join(dir, "backup.json"))
}

func verify(src *os.File, archive string, key ed25519.PublicKey) error {
	raw, err := os.ReadFile(archive + ".sig")
	if err != nil {
		return fmt.Errorf("the signature is missing: %w", err)
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return errors.New("the signature is not valid")
	}
	h := sha256.New()
	if _, err := io.Copy(h, src); err != nil {
		return err
	}
	if !ed25519.Verify(key, signedText(filepath.Base(archive), hex.EncodeToString(h.Sum(nil))), sig) {
		return errors.New("the signature does not match, so this archive was changed, renamed or made by someone else")
	}
	_, err = src.Seek(0, io.SeekStart)
	return err
}

func unpack(in io.Reader, dir string) error {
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

// checkCreated compares the time inside an archive with the one in its name.
func checkCreated(name, file string) error {
	raw, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var m manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	want, err := archiveTime(name)
	if err != nil {
		return err
	}
	if !m.Created.Equal(want) {
		return fmt.Errorf("this archive was made %s, which is not what its name says", m.Created.Format(time.RFC3339))
	}
	return nil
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
