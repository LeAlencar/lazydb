// Package approval carries one immutable MCP call per private local connection.
// Only the operator's terminal listens. There is no store of reusable decisions.
package approval

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	maxFrame   = 64 << 10
	maxWait    = 2 * time.Minute
	maxPending = 32
)

var ErrUnavailable = errors.New("approvals need a private absolute directory owned by this user on Linux or macOS")

// Operation contains only review data. Never send a DSN or provider settings.
type Operation struct {
	Tool, Profile, Environment, Connection, Scope string
	SQL, Report, Directory                        string
	Params, Masks, Formats                        []string
	Rows                                          int
	ResultBytes, FileBytes, CombinedBytes         int64
	Page                                          bool
	PageToken                                     string
	ExpiresAt                                     *time.Time
	ActivityID                                    string `json:",omitempty"`
}

type envelope struct {
	Operation
	Session, Nonce string
	Deadline       time.Time
}

func socket(dir string) (string, error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || !privateDir(dir) {
		return "", ErrUnavailable
	}
	return filepath.Join(dir, "review.sock"), nil
}

// Client belongs to exactly one stdio session.
type Client struct{ dir, session string }

func NewClient(dir string) (*Client, error) {
	if _, err := socket(dir); err != nil {
		return nil, err
	}
	return &Client{dir, rand.Text()}, nil
}

// Approve waits within the existing call budget. Only the digest of this exact
// frame (including a fresh nonce) returned over this connection grants consent.
// The same-UID check authenticates the peer, not the digest.
func (c *Client) Approve(ctx context.Context, op Operation) bool {
	ctx, cancel := context.WithTimeout(ctx, maxWait)
	defer cancel()
	path, err := socket(c.dir)
	if err != nil {
		return false
	}
	deadline, _ := ctx.Deadline()
	data, err := json.Marshal(envelope{op, c.session, rand.Text(), deadline})
	if err != nil || len(data) >= maxFrame {
		return false
	}
	conn, err := new(net.Dialer).DialContext(ctx, "unix", path)
	if err != nil {
		return false
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if !sameUser(conn.(*net.UnixConn)) || conn.SetDeadline(deadline) != nil {
		return false
	}
	if _, err = conn.Write(append(data, '\n')); err != nil {
		return false
	}
	var answer [sha256.Size]byte
	_, err = io.ReadFull(conn, answer[:])
	return err == nil && answer == sha256.Sum256(data) && ctx.Err() == nil && time.Now().Before(deadline)
}

// Request disappears when the calling connection goes away. Rejecting it
// closes that connection without writing any response.
type Request struct {
	envelope
	decide func(bool)
}

func (r *Request) Decide(approve bool) { r.decide(approve) }

type Event struct {
	Request *Request
	Removed bool
}

type Inbox struct {
	Events <-chan Event
	cancel context.CancelFunc
	done   chan struct{}
}

func Listen(parent context.Context, dir string) (*Inbox, error) {
	path, err := socket(dir)
	if err != nil {
		return nil, err
	}
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, errors.New("cannot start local approval inbox, check directory and existing socket")
	}
	if os.Chmod(path, 0600) != nil {
		l.Close()
		return nil, ErrUnavailable
	}
	ctx, cancel := context.WithCancel(parent)
	events := make(chan Event)
	i := &Inbox{events, cancel, make(chan struct{})}
	go func() {
		defer close(i.done)
		defer close(events)
		var calls sync.WaitGroup
		defer calls.Wait()
		defer cancel()
		stop := context.AfterFunc(ctx, func() { l.Close() })
		defer stop()
		defer l.Close()
		slots := make(chan struct{}, maxPending)
		for {
			conn, err := l.AcceptUnix()
			if err != nil {
				return
			}
			select {
			case slots <- struct{}{}:
				calls.Go(func() {
					defer func() { <-slots }()
					receive(ctx, conn, events)
				})
			default:
				conn.Close()
			}
		}
	}()
	return i, nil
}

func (i *Inbox) Close() {
	i.cancel()
	<-i.done
}

func receive(ctx context.Context, conn *net.UnixConn, events chan<- Event) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if !sameUser(conn) || conn.SetDeadline(time.Now().Add(3*time.Second)) != nil {
		return
	}
	reader := bufio.NewReaderSize(conn, maxFrame)
	line, err := reader.ReadSlice('\n')
	if err != nil {
		return
	}
	data := line[:len(line)-1]
	var r Request
	if json.Unmarshal(data, &r.envelope) != nil || r.Session == "" || r.Nonce == "" ||
		r.Tool != "query" && r.Tool != "run_report" && r.Tool != "propose_export" || r.SQL == "" ||
		time.Until(r.Deadline) <= 0 || time.Until(r.Deadline) > maxWait || conn.SetDeadline(r.Deadline) != nil {
		return
	}
	decision := make(chan bool, 1)
	var once sync.Once
	r.decide = func(allow bool) { once.Do(func() { decision <- allow }) }
	// EOF, extra input or a read deadline withdraws a pending decision.
	go func() { _, _ = reader.ReadByte(); r.Decide(false) }()
	select {
	case events <- Event{&r, false}:
	case <-decision:
		return
	case <-ctx.Done():
		return
	}
	select {
	case allow := <-decision:
		if allow && ctx.Err() == nil && time.Now().Before(r.Deadline) {
			// Bind the response to exactly what the terminal reviewed.
			if reviewed, err := json.Marshal(r.envelope); err == nil {
				reply := sha256.Sum256(reviewed)
				_, _ = conn.Write(reply[:])
			}
		}
	case <-ctx.Done():
		return
	}
	conn.Close()
	select {
	case events <- Event{&r, true}:
	case <-ctx.Done():
	}
}
