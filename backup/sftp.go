package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"sort"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// SFTP copies archives to another server.
type SFTP struct {
	Host       string
	Port       string
	User       string
	Dir        string
	Password   string
	Key        []byte
	KnownHosts string
	Keep       int
}

// Name identifies the destination in messages.
func (s *SFTP) Name() string { return "SFTP" }

// Store uploads the archive and its checksum, then removes the oldest ones.
func (s *SFTP) Store(ctx context.Context, archive string) error {
	client, closeAll, err := s.connect(ctx)
	if err != nil {
		return err
	}
	defer closeAll()
	if err := client.MkdirAll(s.Dir); err != nil {
		return fmt.Errorf("creating %s: %w", s.Dir, err)
	}
	for _, source := range []string{archive, archive + ".sha256"} {
		if err := s.upload(client, source); err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(source), err)
		}
	}
	return s.prune(client)
}

func (s *SFTP) connect(ctx context.Context) (*sftp.Client, func(), error) {
	check, err := knownhosts.New(s.KnownHosts)
	if err != nil {
		return nil, nil, fmt.Errorf("known hosts: %w", err)
	}
	address := net.JoinHostPort(s.Host, s.Port)
	algorithms, err := hostKeyAlgorithms(check, address)
	if err != nil {
		return nil, nil, err
	}
	var auth []ssh.AuthMethod
	if len(s.Key) > 0 {
		signer, err := ssh.ParsePrivateKey(s.Key)
		if err != nil {
			return nil, nil, fmt.Errorf("SFTP key: %w", err)
		}
		auth = append(auth, ssh.PublicKeys(signer))
	}
	if s.Password != "" {
		auth = append(auth, ssh.Password(s.Password))
	}
	conn, err := (&net.Dialer{Timeout: 30 * time.Second}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, nil, err
	}
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	sc, chans, reqs, err := ssh.NewClientConn(conn, address, &ssh.ClientConfig{
		User: s.User, Auth: auth, HostKeyCallback: check, HostKeyAlgorithms: algorithms,
	})
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	conn.SetDeadline(time.Time{})
	// Closing the connection is what stops a stuck transfer.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	client := ssh.NewClient(sc, chans, reqs)
	files, err := sftp.NewClient(client)
	if err != nil {
		stop()
		client.Close()
		return nil, nil, err
	}
	return files, func() { stop(); files.Close(); client.Close() }, nil
}

// hostKeyAlgorithms returns the key types known for a host, so the server
// presents one that can be checked.
func hostKeyAlgorithms(check ssh.HostKeyCallback, address string) ([]string, error) {
	err := check(address, &net.TCPAddr{}, unknownKey{})
	var keyErr *knownhosts.KeyError
	if !errors.As(err, &keyErr) || len(keyErr.Want) == 0 {
		return nil, fmt.Errorf("%s is not in the known hosts file", address)
	}
	var out []string
	for _, k := range keyErr.Want {
		if t := k.Key.Type(); t == ssh.KeyAlgoRSA {
			out = append(out, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256)
		} else {
			out = append(out, t)
		}
	}
	return out, nil
}

type unknownKey struct{}

func (unknownKey) Type() string                        { return "none" }
func (unknownKey) Marshal() []byte                     { return []byte("none") }
func (unknownKey) Verify([]byte, *ssh.Signature) error { return errors.New("not a key") }

func (s *SFTP) upload(client *sftp.Client, source string) error {
	src, err := os.Open(source)
	if err != nil {
		return err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	final := path.Join(s.Dir, filepath.Base(source))
	partial := final + ".part"
	dst, err := client.OpenFile(partial, os.O_CREATE|os.O_TRUNC|os.O_WRONLY)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if err = errors.Join(err, dst.Close()); err != nil {
		return err
	}
	stored, err := client.Stat(partial)
	if err != nil {
		return err
	}
	if stored.Size() != info.Size() {
		return fmt.Errorf("uploaded %d of %d bytes", stored.Size(), info.Size())
	}
	return client.Rename(partial, final)
}

func (s *SFTP) prune(client *sftp.Client) error {
	entries, err := client.ReadDir(s.Dir)
	if err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		if archiveName.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	if len(names) <= s.Keep {
		return nil
	}
	sort.Strings(names)
	var errs []error
	for _, name := range names[:len(names)-s.Keep] {
		p := path.Join(s.Dir, name)
		errs = append(errs, client.Remove(p))
		if err := client.Remove(p + ".sha256"); !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
