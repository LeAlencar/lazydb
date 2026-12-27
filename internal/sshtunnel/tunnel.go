package sshtunnel

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

// One authenticated transport per database pool. Opening a new physical
// database connection opens another direct-tcpip channel over that transport.
type Tunnel struct {
	client *ssh.Client
	once   sync.Once
}

func (t *Tunnel) Close() {
	if t != nil {
		t.once.Do(func() { t.client.Close() })
	}
}

func Open(ctx context.Context, cfg Config) (*Tunnel, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	path := cfg.KnownHosts
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, errors.New("cannot locate SSH known_hosts")
		}
		path = filepath.Join(home, ".ssh", "known_hosts")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("cannot read SSH known_hosts file")
	}
	verify, err := knownhosts.New(path)
	if err != nil {
		return nil, errors.New("cannot parse SSH known_hosts file")
	}
	socket := os.Getenv("SSH_AUTH_SOCK")
	if socket == "" {
		return nil, errors.New("SSH agent required, set SSH_AUTH_SOCK")
	}
	var d net.Dialer
	local, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		return nil, errors.New("cannot reach SSH agent")
	}
	defer local.Close()
	// Agent RPCs and NewClientConn do not take a context. A stalled
	// signature request must be cancellable just like a stalled handshake.
	stopAgent := context.AfterFunc(ctx, func() { local.Close() })
	defer stopAgent()
	signers, err := agent.NewClient(local).Signers()
	if err != nil || len(signers) == 0 {
		return nil, errors.New("no keys available from SSH agent")
	}
	addr := cfg.Address()
	raw, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, errors.New("cannot reach SSH host")
	}
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	conn, channels, requests, err := ssh.NewClientConn(raw, addr, &ssh.ClientConfig{
		User:            cfg.User,
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(signers...)},
		HostKeyCallback: verify,
	})
	if !stop() || ctx.Err() != nil {
		raw.Close()
		return nil, ctx.Err()
	}
	if err != nil {
		var unknown *knownhosts.KeyError
		var revoked *knownhosts.RevokedError
		if errors.As(err, &unknown) || errors.As(err, &revoked) {
			return nil, errors.New("SSH host key verification failed, check known_hosts")
		}
		return nil, errors.New("SSH handshake or agent authentication failed")
	}
	return &Tunnel{client: ssh.NewClient(conn, channels, requests)}, nil
}

// Dialer pins all pooled connections and cancellation requests to one
// destination. A server redirect cannot silently change the forwarding target.
type Dialer struct {
	tunnel *Tunnel
	target string
}

func (t *Tunnel) ForTarget(target string) Dialer {
	return Dialer{t, target}
}

// HostName tells go-mssqldb to leave DNS resolution to the SSH server.
func (d Dialer) HostName() string {
	host, _, _ := net.SplitHostPort(d.target)
	return host
}

func (d Dialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if network != "tcp" || addr != d.target {
		return nil, errors.New("unexpected SSH forwarding destination")
	}
	channel, err := d.tunnel.client.DialContext(ctx, network, addr)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("cannot forward database connection over SSH")
	}
	// SSH channel connections lack deadlines. A private pipe implements
	// them for driver cancellation without exposing a local listening port.
	local, bridge := net.Pipe()
	copyStream := func(dst, src net.Conn) {
		io.Copy(dst, src)
		bridge.Close()
		channel.Close()
	}
	go copyStream(bridge, channel)
	go copyStream(channel, bridge)
	return &forwardedConn{local, targetAddr(addr)}, nil
}

type targetAddr string

func (a targetAddr) Network() string { return "tcp" }
func (a targetAddr) String() string  { return string(a) }

// pgx uses RemoteAddr to establish a separate cancellation connection.
type forwardedConn struct {
	net.Conn
	target targetAddr
}

func (c *forwardedConn) RemoteAddr() net.Addr { return c.target }
