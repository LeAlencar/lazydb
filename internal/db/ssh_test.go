//go:build unix

package db

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/lealencar/lazydb/internal/sshtunnel"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

func fixtureKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func fixtureListener(t *testing.T, network, addr string) net.Listener {
	t.Helper()
	l, err := net.Listen(network, addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

// A single authenticated jump connection. Only the fixture agent has the
// client key. The server never dials an address supplied by the SSH client.
func fixtureSSH(t *testing.T, handle func(ssh.NewChannel)) (*sshtunnel.Config, <-chan struct{}) {
	t.Helper()
	key := fixtureKey(t)
	pub, err := ssh.NewPublicKey(key.Public())
	if err != nil {
		t.Fatal(err)
	}
	ring := agent.NewKeyring()
	if err := ring.Add(agent.AddedKey{PrivateKey: key}); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "ldb-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := fixtureListener(t, "unix", filepath.Join(dir, "agent"))
	t.Setenv("SSH_AUTH_SOCK", socket.Addr().String())
	go func() {
		if c, err := socket.Accept(); err == nil {
			defer c.Close()
			agent.ServeAgent(ring, c)
		}
	}()

	server := &ssh.ServerConfig{PublicKeyCallback: func(c ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if c.User() == "agent" && bytes.Equal(k.Marshal(), pub.Marshal()) {
			return &ssh.Permissions{}, nil
		}
		return nil, errors.New("denied")
	}}
	signer, err := ssh.NewSignerFromKey(fixtureKey(t))
	if err != nil {
		t.Fatal(err)
	}
	server.AddHostKey(signer)
	listener := fixtureListener(t, "tcp", "127.0.0.1:0")
	addr := listener.Addr().String()
	path := filepath.Join(dir, "known_hosts")
	if err := os.WriteFile(path, []byte(knownhosts.Line([]string{addr}, signer.PublicKey())+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := sshtunnel.Parse("agent@"+addr, path)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		raw, err := listener.Accept()
		if err != nil {
			return
		}
		defer raw.Close()
		raw.SetDeadline(time.Now().Add(30 * time.Second))
		conn, channels, requests, err := ssh.NewServerConn(raw, server)
		if err != nil {
			return
		}
		defer conn.Close()
		go ssh.DiscardRequests(requests)
		for ch := range channels {
			if ch.ChannelType() != "direct-tcpip" || handle == nil {
				ch.Reject(ssh.Prohibited, "do_not_emit")
				continue
			}
			handle(ch)
		}
	}()
	return cfg, done
}

func waitForClose(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("SSH connection was not closed")
	}
}

const privateHost = "database.internal.invalid"

func forwardTo(target string) func(ssh.NewChannel) {
	return func(ch ssh.NewChannel) {
		var req struct {
			Host       string
			Port       uint32
			Origin     string
			OriginPort uint32
		}
		_, port, _ := net.SplitHostPort(target)
		if ssh.Unmarshal(ch.ExtraData(), &req) != nil || req.Host != privateHost || strconv.Itoa(int(req.Port)) != port {
			ch.Reject(ssh.Prohibited, "unexpected destination")
			return
		}
		dst, err := net.DialTimeout("tcp", target, 3*time.Second)
		if err != nil {
			ch.Reject(ssh.ConnectionFailed, "unavailable")
			return
		}
		stream, requests, err := ch.Accept()
		if err != nil {
			dst.Close()
			return
		}
		go ssh.DiscardRequests(requests)
		go func() { io.Copy(dst, stream); dst.Close() }()
		go func() { io.Copy(stream, dst); stream.Close() }()
	}
}

func TestSSHDrivers(t *testing.T) {
	for _, env := range []string{"LAZYDB_TEST_DSN", "LAZYDB_TEST_MYSQL_DSN", "LAZYDB_TEST_MARIADB_DSN", "LAZYDB_TEST_SQLSERVER_DSN", "LAZYDB_TEST_ORACLE_DSN"} {
		t.Run(env, func(t *testing.T) {
			dsn := os.Getenv(env)
			if dsn == "" {
				t.Skip("requires an isolated TCP database fixture")
			}
			u, err := url.Parse(dsn)
			if err != nil || u.Port() == "" || !net.ParseIP(u.Hostname()).IsLoopback() {
				t.Skip("requires a loopback fixture URL with an explicit port")
			}
			cfg, done := fixtureSSH(t, forwardTo(u.Host))
			u.Host = net.JoinHostPort(privateHost, u.Port())
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			b, err := OpenWithSSH(ctx, u.String(), true, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			cancel() // As in the TUI and MCP, the setup deadline has ended.
			if b.Host() != privateHost {
				t.Fatal("lost target hostname")
			}
			query := "SELECT 1 AS n"
			if b.Driver() == "oracle" {
				query += " FROM DUAL"
			}
			ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
			defer stop()
			r, err := b.ReadQuery(ctx, query, 1)
			if err != nil || len(r.Rows) != 1 || r.Rows[0][0] != "1" {
				t.Fatal("tunneled query failed")
			}
			b.Close()
			waitForClose(t, done)
		})
	}
}

func TestSSHRequiresPinnedHostAndAgent(t *testing.T) {
	for _, mode := range []string{"unknown", "changed", "missing agent", "denied forwarding"} {
		t.Run(mode, func(t *testing.T) {
			cfg, done := fixtureSSH(t, nil)
			want := "host key"
			switch mode {
			case "unknown":
				if err := os.WriteFile(cfg.KnownHosts, nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "changed":
				key, err := ssh.NewPublicKey(fixtureKey(t).Public())
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(cfg.KnownHosts, []byte(knownhosts.Line([]string{cfg.Address()}, key)), 0600); err != nil {
					t.Fatal(err)
				}
			case "missing agent":
				t.Setenv("SSH_AUTH_SOCK", "")
				want = "agent"
			case "denied forwarding":
				want = "cannot open database"
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			b, err := OpenWithSSH(ctx, "postgres://user:do_not_emit@database.internal.invalid/db?sslmode=disable", true, cfg)
			if b != nil || err == nil || strings.Contains(err.Error(), "do_not_emit") || !strings.Contains(err.Error(), want) {
				t.Fatalf("expected safe %s error", want)
			}
			if mode != "missing agent" {
				waitForClose(t, done)
			}
		})
	}
}

func TestSSHCancelDuringSetup(t *testing.T) {
	for _, mode := range []string{"handshake", "channel", "database"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cfg, done := fixtureSSH(t, func(ch ssh.NewChannel) {
				if mode == "database" {
					stream, requests, err := ch.Accept()
					if err != nil {
						return
					}
					go ssh.DiscardRequests(requests)
					var first [1]byte
					io.ReadFull(stream, first[:])
				}
				cancel()
			})
			if mode == "handshake" {
				l := fixtureListener(t, "tcp", "127.0.0.1:0")
				cfg.Port = l.Addr().(*net.TCPAddr).Port
				closed := make(chan struct{})
				done = closed
				go func() {
					defer close(closed)
					c, err := l.Accept()
					if err != nil {
						return
					}
					defer c.Close()
					cancel()
					io.Copy(io.Discard, c)
				}()
			}
			b, err := OpenWithSSH(ctx, "postgres://user@database.internal.invalid/db?sslmode=disable", true, cfg)
			if b != nil || !errors.Is(err, context.Canceled) {
				t.Fatal("expected cancelled connection")
			}
			waitForClose(t, done)
		})
	}
}

// Complete a PostgreSQL startup and ping only after TLS verification.
func tlsPostgres(t *testing.T, name string) (address, root string, result <-chan error) {
	t.Helper()
	key := fixtureKey(t)
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(t.TempDir(), "root.pem")
	if err := os.WriteFile(root, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	l := fixtureListener(t, "tcp", "127.0.0.1:0")
	errs := make(chan error, 1)
	go func() {
		raw, err := l.Accept()
		if err != nil {
			errs <- err
			return
		}
		defer raw.Close()
		raw.SetDeadline(time.Now().Add(5 * time.Second))
		c := tls.Server(raw, &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, NextProtos: []string{"postgresql"}})
		err = c.Handshake()
		errs <- err
		if err != nil || c.ConnectionState().ServerName != privateHost {
			return
		}
		p := pgproto3.NewBackend(c, c)
		if _, err := p.ReceiveStartupMessage(); err != nil {
			return
		}
		p.Send(&pgproto3.AuthenticationOk{})
		p.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
		if p.Flush() != nil {
			return
		}
		for {
			if _, err := p.Receive(); err != nil {
				return
			}
			p.Send(&pgproto3.EmptyQueryResponse{})
			p.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
			if p.Flush() != nil {
				return
			}
		}
	}()
	return l.Addr().String(), root, errs
}

func TestSSHPostgresVerifyFull(t *testing.T) {
	for _, name := range []string{privateHost, "wrong.invalid"} {
		t.Run(name, func(t *testing.T) {
			addr, root, result := tlsPostgres(t, name)
			cfg, done := fixtureSSH(t, forwardTo(addr))
			_, port, _ := net.SplitHostPort(addr)
			dsn := "postgres://user@" + net.JoinHostPort(privateHost, port) + "/db?sslmode=verify-full&sslnegotiation=direct&sslrootcert=" + url.QueryEscape(root)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			b, err := OpenWithSSH(ctx, dsn, true, cfg)
			if b != nil {
				b.Close()
			}
			select {
			case handshakeErr := <-result:
				if (handshakeErr == nil) != (name == privateHost) || (err == nil) != (name == privateHost) {
					t.Fatalf("unexpected TLS verification outcome: %v, %v", handshakeErr, err)
				}
			case <-ctx.Done():
				t.Fatal("TLS server never received a connection")
			}
			waitForClose(t, done)
		})
	}
}

func TestSSHChannelDeadlineAndDisconnect(t *testing.T) {
	accepted := make(chan ssh.Channel, 1)
	cfg, done := fixtureSSH(t, func(ch ssh.NewChannel) {
		c, requests, err := ch.Accept()
		if err == nil {
			go ssh.DiscardRequests(requests)
			accepted <- c
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tunnel, err := sshtunnel.Open(ctx, *cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer tunnel.Close()
	const target = "database.internal.invalid:5432"
	d := tunnel.ForTarget(target)
	if _, err := d.DialContext(ctx, "tcp", "other.invalid:5432"); err == nil {
		t.Fatal("accepted a redirect")
	}
	if _, err := d.DialContext(ctx, "unix", target); err == nil {
		t.Fatal("accepted a non-TCP connection")
	}
	c, err := d.DialContext(ctx, "tcp", target)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.RemoteAddr().Network() != "tcp" || c.RemoteAddr().String() != target {
		t.Fatal("lost cancellation address")
	}
	if err := c.SetReadDeadline(time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("driver read deadline ignored")
	}
	if err := c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	(<-accepted).Close()
	if _, err := c.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("remote disconnect did not unblock read")
	}
	tunnel.Close()
	waitForClose(t, done)
}

func TestSSHStalledAgent(t *testing.T) {
	cfg, _ := fixtureSSH(t, nil)
	l := fixtureListener(t, "unix", filepath.Join(filepath.Dir(cfg.KnownHosts), "stalled"))
	t.Setenv("SSH_AUTH_SOCK", l.Addr().String())
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		var first [1]byte
		io.ReadFull(c, first[:])
		cancel()
		io.Copy(io.Discard, c)
	}()
	b, err := OpenWithSSH(ctx, "mysql://user@database.invalid/db", true, cfg)
	if b != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("cancel did not interrupt SSH agent")
	}
	waitForClose(t, done)
}
