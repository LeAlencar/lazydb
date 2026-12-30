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
	errGrantScope   = errcode.InvalidInput.New("use a task ID, distinct read-only tools or one report, a lifetime of 1s to 1h and positive MCP limits")
	errGrantProfile = errcode.PermissionDenied.New("task grants require one exact, valid, non-production saved profile")
)

// GrantTools is a closed subset. Adding a policy tool must not automatically
// make it available to temporary sessions.
func GrantTools() []string {
	return []string{"ping", "schemas", "tables", "describe", "context", "join", "query"}
}

type GrantScope struct {
	Profile   string       `json:"profile"`
	Task      string       `json:"task"`
	Tools     []string     `json:"tools"`
	AllowSQL  bool         `json:"allow_sql,omitempty"`
	TimeoutMS int64        `json:"timeout_ms"`
	MaxRows   int          `json:"max_rows"`
	MaxBytes  int64        `json:"max_bytes"`
	Budget    *GrantBudget `json:"budget,omitempty"`
}

// Grant is also the local operator receipt. Never include connection settings.
type Grant struct {
	ID string `json:"id"`
	GrantScope
	Report    string          `json:"report,omitempty"`
	Formats   []string        `json:"formats,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
	ExpiresAt time.Time       `json:"expires_at"`
	Status    string          `json:"status"`
	Remaining *GrantRemaining `json:"remaining,omitempty"`
}

func (g grantFile) compile() (*Policy, error) {
	ttl := g.ExpiresAt.Sub(g.CreatedAt)
	if g.Remaining != nil || !g.Budget.valid(g.Output != nil) {
		return nil, errcode.InvalidInput.New("use positive task totals and set total exports only for an export grant")
	}
	if !grantID.MatchString(g.ID) || !publicName.MatchString(g.Task) || g.CreatedAt.IsZero() ||
		ttl < time.Second || ttl > maxGrantTTL || len(g.Tools) == 0 ||
		g.Status != "active" && g.Status != "revoked" {
		return nil, errGrantScope
	}
	file := policyFile{
		Profile: g.Profile, Mode: "database-role", Tools: g.Tools,
		ExpiresAt: new(g.ExpiresAt.Format(time.RFC3339Nano)),
		Limits:    executionLimits{TimeoutMS: &g.TimeoutMS, MaxRows: &g.MaxRows, MaxBytes: &g.MaxBytes},
	}
	if g.AllowSQL {
		return g.compileSQLExport(file)
	}
	if g.Output != nil {
		if err := g.configureReport(&file); err != nil {
			return nil, err
		}
	} else {
		if g.Report != "" || g.Formats != nil || g.MaxRows > db.MaxPageSize || g.MaxBytes > MaxGrantBytes {
			return nil, errGrantScope
		}
		for _, name := range g.Tools {
			if !slices.Contains(GrantTools(), name) {
				return nil, errGrantScope
			}
		}
	}
	p, err := file.compile()
	if err != nil {
		if g.Output != nil {
			return nil, errGrantReport
		}
		return nil, errGrantScope
	}
	return p, nil
}

// ValidateGrant checks the same scope and saved profile as CreateGrant
// without opening the grant store or returning a usable ID.
func ValidateGrant(scope GrantScope, ttl time.Duration) error {
	return newGrant(scope, ttl).prepare()
}

// CreateGrant validates the saved name offline. Only MCP startup resolves it.
func CreateGrant(scope GrantScope, ttl time.Duration) (Grant, error) {
	return newGrant(scope, ttl).create()
}

func newGrant(scope GrantScope, ttl time.Duration) grantFile {
	now := time.Now().UTC()
	return grantFile{Grant: Grant{ID: rand.Text(), GrantScope: scope, CreatedAt: now, ExpiresAt: now.Add(ttl), Status: "active"}}
}

func (g grantFile) prepare() error {
	p, err := g.compile()
	if err != nil {
		return err
	}
	c, ok := grantProfile(g.Profile)
	if !ok {
		return errGrantProfile
	}
	if g.Output != nil {
		if err := g.pinReport(p, c); err != nil {
			if g.AllowSQL {
				return errGrantSQLExport
			}
			return err
		}
	}
	return nil
}

func (g grantFile) create() (Grant, error) {
	if err := g.prepare(); err != nil {
		return Grant{}, err
	}
	root, err := grantRoot(true)
	if err != nil {
		return Grant{}, errGrantStore
	}
	defer root.Close()
	account := g.account()
	if account == nil {
		return saveGrant(root, g)
	}
	if err := account.create(root); err != nil {
		return Grant{}, err
	}
	receipt, err := saveGrant(root, g)
	if err != nil {
		root.Remove(account.name)
		return Grant{}, err
	}
	receipt.Remaining = account.remaining(account.limits)
	return receipt, nil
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
	if g.Output != nil {
		g.Output.ScopeHash = g.scopeHash()
	}
	receipt, err := saveGrant(root, g.grantFile)
	// Missing accounting must never prevent revocation.
	if err == nil {
		_ = receipt.readRemaining()
	}
	return receipt, err
}

func grantProfile(profile string) (config.Connection, bool) {
	path, err := config.Path()
	if err != nil {
		return config.Connection{}, false
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return config.Connection{}, false
	}
	cfg, err := config.LoadFromPath(path)
	if err != nil {
		return config.Connection{}, false
	}
	i, err := cfg.Find(profile)
	if err != nil {
		return config.Connection{}, false
	}
	c := cfg.Connections[i]
	return c, !c.Production && c.Validate() == nil
}

// A binding belongs to one stdio session. All calls, including connection
// setup, share one monitor. A missing or changed record permanently cancels
// this binding, even if a file later reappears under the same ID.
type grantBinding struct {
	id, profile, task, report string
	output                    *grantOutput
	account                   *grantAccount
	record                    []byte
	ctx                       context.Context
	cancel                    context.CancelFunc

	mu         sync.Mutex
	configInfo os.FileInfo
}

// LoadGrant starts a monitor tied to the caller's session context. The
// caller must cancel the context when the stdio server exits.
func LoadGrant(session context.Context, id string) (*Policy, error) {
	return loadGrant(session, id, nil)
}

func loadGrant(session context.Context, id string, reviews *reviewSession) (*Policy, error) {
	root, err := grantRoot(false)
	if err != nil {
		return nil, errGrant
	}
	defer root.Close()
	g, err := readGrant(root, id)
	if err != nil || g.Status != "active" || g.CreatedAt.After(time.Now()) {
		return nil, errGrant
	}
	if g.AllowSQL && reviews == nil {
		return nil, errcode.PermissionDenied.New("SQL export grants require mcp --grant ID --require-approval DIR")
	}
	p := g.policy
	if err := p.CheckExpiry(); err != nil {
		return nil, err
	}
	b := &grantBinding{id: id, profile: g.Profile, task: g.Task, report: g.Report, output: g.Output, record: g.data}
	b.account = g.account()
	if b.account != nil {
		if _, err := b.account.update(session, nil); err != nil {
			return nil, errGrant
		}
	}
	c, ok := b.checkedProfile()
	if !ok {
		return nil, errGrantProfile
	}
	if g.Output != nil {
		if !b.reportAllowed() {
			return nil, errGrant
		}
		p, err = p.WithProfile(c)
		if err != nil {
			return nil, errGrantProfile
		}
	}
	b.ctx, b.cancel = context.WithDeadline(session, g.ExpiresAt)
	p.grant = b
	go p.grant.watch()
	return p, nil
}

func (b *grantBinding) checkedProfile() (config.Connection, bool) {
	c, ok := grantProfile(b.profile)
	return c, ok && (b.output == nil || reportProfileHash(c, b.report) == b.output.ProfileHash)
}

// A saved profile can be removed or marked as production mid-session.
// A report grant must also detect mask changes even if the file's size
// and timestamp are preserved. Tool-only grants can use the stat cache.
func (b *grantBinding) profileAllowed() bool {
	if b.output != nil {
		_, ok := b.checkedProfile()
		return ok
	}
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
	if _, ok := b.checkedProfile(); !ok {
		return false
	}
	b.configInfo = info
	return true
}

// Revalidate the reviewed files on admission and before releasing a result.
// Check the live record last in case revocation raced with those reads.
func (b *grantBinding) active() bool {
	if b.output != nil && (b.ctx.Err() != nil || !b.reportAllowed()) {
		b.cancel()
		return false
	}
	return b.recordActive()
}

func (b *grantBinding) recordActive() bool {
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
			if !b.recordActive() {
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
