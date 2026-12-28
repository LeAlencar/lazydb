package mcpserver

import (
	"bytes"
	"context"
	"crypto/rand"
	"os"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
)

const (
	maxGrantTTL   = time.Hour
	MaxGrantBytes = maxBytes
	grantPoll     = 200 * time.Millisecond
	errInactive   = toolError("MCP task grant unavailable")
)

var (
	grantID         = regexp.MustCompile(`^[A-Z2-7]{26,64}$`)
	errGrant        = errcode.PermissionDenied.Wrap(errInactive)
	errGrantScope   = errcode.InvalidInput.New("use a task ID, distinct read-only tools, a lifetime of 1s to 1h and positive MCP limits")
	errGrantProfile = errcode.PermissionDenied.New("task grants require one exact, valid, non-production saved profile")
)

// GrantTools is a closed subset. Adding a policy tool must not automatically
// make it available to temporary sessions.
func GrantTools() []string {
	return []string{"ping", "schemas", "tables", "describe", "context", "join", "query"}
}

type GrantScope struct {
	Profile   string   `json:"profile"`
	Task      string   `json:"task"`
	Tools     []string `json:"tools"`
	TimeoutMS int64    `json:"timeout_ms"`
	MaxRows   int      `json:"max_rows"`
	MaxBytes  int64    `json:"max_bytes"`
}

// Grant is also the local operator receipt. Never include connection settings.
type Grant struct {
	ID string `json:"id"`
	GrantScope
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Status    string    `json:"status"`
}

func (g Grant) compile() (*Policy, error) {
	ttl := g.ExpiresAt.Sub(g.CreatedAt)
	if !grantID.MatchString(g.ID) || !publicName.MatchString(g.Task) || g.CreatedAt.IsZero() ||
		ttl < time.Second || ttl > maxGrantTTL || len(g.Tools) == 0 ||
		g.MaxRows > db.MaxPageSize || g.MaxBytes > MaxGrantBytes ||
		g.Status != "active" && g.Status != "revoked" {
		return nil, errGrantScope
	}
	for _, name := range g.Tools {
		if !slices.Contains(GrantTools(), name) {
			return nil, errGrantScope
		}
	}
	p, err := (policyFile{
		Profile: g.Profile, Mode: "database-role", Tools: g.Tools,
		ExpiresAt: new(g.ExpiresAt.Format(time.RFC3339Nano)),
		Limits:    executionLimits{TimeoutMS: &g.TimeoutMS, MaxRows: &g.MaxRows, MaxBytes: &g.MaxBytes},
	}).compile()
	if err != nil {
		return nil, errGrantScope
	}
	return p, nil
}

// CreateGrant validates the saved name offline. Only MCP startup resolves it.
func CreateGrant(scope GrantScope, ttl time.Duration) (Grant, error) {
	now := time.Now().UTC()
	g := Grant{ID: rand.Text(), GrantScope: scope, CreatedAt: now, ExpiresAt: now.Add(ttl), Status: "active"}
	if _, err := g.compile(); err != nil {
		return Grant{}, err
	}
	if !grantProfileAllowed(g.Profile) {
		return Grant{}, errGrantProfile
	}
	root, err := grantRoot(true)
	if err != nil {
		return Grant{}, errGrantStore
	}
	defer root.Close()
	return saveGrant(root, g)
}

func RevokeGrant(id string) (Grant, error) {
	root, err := grantRoot(false)
	if err != nil {
		return Grant{}, errGrant
	}
	defer root.Close()
	g, err := readGrant(root, id)
	if err != nil {
		return Grant{}, errGrant
	}
	g.Status = "revoked"
	return saveGrant(root, g.Grant)
}

func grantProfileAllowed(profile string) bool {
	cfg, err := config.Load()
	if err != nil {
		return false
	}
	i, err := cfg.Find(profile)
	return err == nil && !cfg.Connections[i].Production && cfg.Connections[i].Validate() == nil
}

// A binding belongs to one stdio session. All calls, including connection
// setup, share one monitor. A missing or changed record permanently cancels
// this binding, even if a file later reappears under the same ID.
type grantBinding struct {
	id, profile, task string
	record            []byte
	ctx               context.Context
	cancel            context.CancelFunc

	mu         sync.Mutex
	configInfo os.FileInfo
}

// LoadGrant starts a monitor tied to the caller's session context. The
// caller must cancel the context when the stdio server exits.
func LoadGrant(session context.Context, id string) (*Policy, error) {
	root, err := grantRoot(false)
	if err != nil {
		return nil, errGrant
	}
	defer root.Close()
	g, err := readGrant(root, id)
	if err != nil || g.Status != "active" || g.CreatedAt.After(time.Now()) {
		return nil, errGrant
	}
	p := g.policy
	if err := p.CheckExpiry(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithDeadline(session, g.ExpiresAt)
	p.grant = &grantBinding{id: id, profile: g.Profile, task: g.Task, record: g.data, ctx: ctx, cancel: cancel}
	if !p.grant.profileAllowed() {
		cancel()
		return nil, errGrantProfile
	}
	go p.grant.watch()
	return p, nil
}

// A saved profile can be removed or marked as production mid-session.
// Revalidate on config changes without retaining connection details or
// decoding the whole config on every poll.
func (b *grantBinding) profileAllowed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	path, err := config.Path()
	if err != nil {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if old := b.configInfo; old != nil && os.SameFile(old, info) && old.ModTime() == info.ModTime() && old.Size() == info.Size() {
		return true
	}
	if !grantProfileAllowed(b.profile) {
		return false
	}
	b.configInfo = info
	return true
}

func (b *grantBinding) active() bool {
	if b.ctx.Err() != nil {
		return false
	}
	root, err := grantRoot(false)
	if err == nil {
		defer root.Close()
		data, err := grantBytes(root, b.id)
		if err == nil && bytes.Equal(data, b.record) && b.profileAllowed() {
			return b.ctx.Err() == nil
		}
	}
	b.cancel()
	return false
}

func (b *grantBinding) watch() {
	ticker := time.NewTicker(grantPoll)
	defer ticker.Stop()
	defer b.cancel()
	for {
		select {
		case <-b.ctx.Done():
			return
		case <-ticker.C:
			if !b.active() {
				return
			}
		}
	}
}

// Lifetime allows the pool owner to interrupt blocked I/O on revocation
// while stdio remains open to answer further requests with denials.
func (p *Policy) Lifetime(session context.Context) context.Context {
	if p != nil && p.grant != nil {
		return p.grant.ctx
	}
	return session
}
