package backup

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func newKey(t *testing.T) (ssh.Signer, []byte) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}
	return signer, pem.EncodeToMemory(block)
}

// startServer runs an SFTP server on this machine and returns its address,
// folder and host key.
func startServer(t *testing.T, client ssh.PublicKey) (string, string, ssh.PublicKey) {
	t.Helper()
	host, _ := newKey(t)
	config := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if string(key.Marshal()) != string(client.Marshal()) {
				return nil, errors.New("unknown key")
			}
			return nil, nil
		},
	}
	config.AddHostKey(host)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	root := t.TempDir()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serve(conn, config, root)
		}
	}()
	return listener.Addr().String(), root, host.PublicKey()
}

func serve(conn net.Conn, config *ssh.ServerConfig, root string) {
	_, channels, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(requests)
	for incoming := range channels {
		channel, requests, err := incoming.Accept()
		if err != nil {
			return
		}
		go func() {
			for r := range requests {
				r.Reply(r.Type == "subsystem", nil)
			}
		}()
		server, err := sftp.NewServer(channel, sftp.WithServerWorkingDirectory(root))
		if err != nil {
			return
		}
		server.Serve()
		channel.Close()
	}
}

func target(t *testing.T) (*SFTP, string) {
	t.Helper()
	signer, private := newKey(t)
	address, root, hostKey := startServer(t, signer.PublicKey())
	host, port, _ := net.SplitHostPort(address)
	known := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(known, []byte(knownhosts.Line([]string{knownhosts.Normalize(address)}, hostKey)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return &SFTP{Host: host, Port: port, User: "backup", Dir: "penpot", Key: private, KnownHosts: known, Keep: 2, now: func() time.Time { return time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC) }}, root
}

func trust(t *testing.T, s *SFTP, address string, key ssh.PublicKey) {
	t.Helper()
	if err := os.WriteFile(s.KnownHosts, []byte(knownhosts.Line([]string{knownhosts.Normalize(address)}, key)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func files(archive string) []string { return []string{archive, archive + ".sha256"} }

func archive(t *testing.T, name string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), name)
	for f, body := range map[string]string{file: "archive " + name, file + ".sha256": "sum"} {
		if err := os.WriteFile(f, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return file
}

func TestSFTPStoresAndPrunes(t *testing.T) {
	s, root := target(t)
	dir := filepath.Join(root, "penpot")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "mine.txt"), []byte("keep"), 0o600)
	os.WriteFile(filepath.Join(dir, "penpot-20261031T030000Z.tar.gz.age.part"), []byte("cut off"), 0o600)
	for _, day := range []string{"01", "02", "03"} {
		if err := s.Store(context.Background(), files(archive(t, "penpot-202611"+day+"T030000Z.tar.gz.age"))); err != nil {
			t.Fatal(err)
		}
	}
	var names []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		names = append(names, e.Name())
	}
	want := "mine.txt penpot-20261102T030000Z.tar.gz.age penpot-20261102T030000Z.tar.gz.age.sha256 penpot-20261103T030000Z.tar.gz.age penpot-20261103T030000Z.tar.gz.age.sha256"
	if got := strings.Join(names, " "); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if body, _ := os.ReadFile(filepath.Join(dir, "penpot-20261103T030000Z.tar.gz.age")); !strings.HasPrefix(string(body), "archive penpot-20261103") {
		t.Errorf("content %q", body)
	}
}

func TestSFTPRefusesUnknownOrChangedHost(t *testing.T) {
	for name, line := range map[string]func(address string) string{
		"unknown": func(string) string { return "" },
		"changed": func(address string) string {
			other, _ := newKey(t)
			return knownhosts.Line([]string{knownhosts.Normalize(address)}, other.PublicKey()) + "\n"
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, root := target(t)
			os.WriteFile(s.KnownHosts, []byte(line(net.JoinHostPort(s.Host, s.Port))), 0o600)
			if err := s.Store(context.Background(), files(archive(t, "penpot-20261101T030000Z.tar.gz.age"))); err == nil {
				t.Fatal("connected anyway")
			}
			if entries, _ := os.ReadDir(root); len(entries) != 0 {
				t.Error("something was uploaded")
			}
		})
	}
}

func TestSFTPRefusesWrongKey(t *testing.T) {
	s, _ := target(t)
	_, s.Key = newKey(t)
	if err := s.Store(context.Background(), files(archive(t, "penpot-20261101T030000Z.tar.gz.age"))); err == nil {
		t.Fatal("connected with the wrong key")
	}
}
