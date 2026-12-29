package mcpserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/privatedb"
	"github.com/lealencar/lazydb/internal/privatefile"
)

const (
	contextKey         = "mcp-context.key"
	maxCachedContexts  = 32
	errContextCache    = toolError("cannot save private context snapshot, check local storage")
	contextCacheSchema = `CREATE TABLE IF NOT EXISTS snapshots (
		slot TEXT PRIMARY KEY, token TEXT NOT NULL, expires INTEGER NOT NULL, data BLOB NOT NULL
	)`
)

// Only a TOML grant can enable persistence. Its location and discovery name
// identify the replacement slot, independently of the secrets used to open it.
type contextCache struct {
	path, public, slot, grant, profile string
	ttl                                time.Duration
	target                             []byte
}

func (file policyFile) compileAt(path, public string) (*Policy, error) {
	p, err := file.compile()
	if err != nil || file.ContextTTLSeconds == nil {
		return p, err
	}
	seconds := *file.ContextTTLSeconds
	path, err = filepath.Abs(path)
	if err != nil || !p.tools["context"] || seconds < 1 || seconds > 86400 {
		return nil, errPolicy
	}
	p.cache = &contextCache{
		path: path, public: public, slot: fingerprint([]string{path, public}),
		grant: fingerprint(file), ttl: time.Duration(seconds) * time.Second,
	}
	return p, nil
}

// WithContextTarget binds the actual opened backend before catalog wrapping.
// Never resolve a provider a second time or retain the DSN in the policy.
func (p *Policy) WithContextTarget(pool db.Backend, c *config.Connection, dsn string) (*Policy, error) {
	if p == nil || p.cache == nil {
		return p, nil
	}
	if c == nil || p.profile != c.Name || dsn == "" {
		return nil, errPolicy
	}
	bound, cache := *p, *p.cache
	cache.profile = fingerprint(c)
	target, err := db.TargetFingerprint(pool, "lazydb/mcp-context/v1", cache.slot, cache.grant, cache.profile, dsn)
	if err != nil || cache.profile == "" || cache.grant == "" {
		return nil, errPolicy
	}
	cache.target = target[:]
	bound.cache = &cache
	return &bound, nil
}

// Re-read the selected grant and offline profile both at admission and after
// live catalog work. Never broaden an open session when a file changes.
func (p *Policy) contextCurrent(ctx context.Context) bool {
	if p == nil || p.cache == nil {
		return true
	}
	c := p.cache
	if c.target == nil || p.interrupted(ctx) != nil {
		return false
	}
	var live *Policy
	if c.public == "" {
		live, _ = LoadPolicy(c.path)
	} else if d, err := LoadDiscovery(c.path); err == nil {
		live = d.grants[c.public]
	}
	if live == nil || live.cache == nil || live.cache.grant != c.grant || live.CheckExpiry() != nil {
		return false
	}
	cfg, err := config.Load()
	if err != nil {
		return false
	}
	i, err := cfg.Find(p.profile)
	return err == nil && fingerprint(cfg.Connections[i]) == c.profile && p.interrupted(ctx) == nil
}

func openContextCache(create bool) (*sql.DB, error) {
	path, err := config.Path()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(filepath.Dir(path), "mcp-context")
	if create && os.MkdirAll(dir, 0700) != nil {
		return nil, errContextCache
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || !grantPrivate(info) {
		return nil, errContextCache
	}
	file := filepath.Join(dir, "snapshots.db")
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		info, err := os.Lstat(file + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || !grantPrivate(info) {
			return nil, errContextCache
		}
	}
	if create {
		return privatedb.Open(file, contextCacheSchema)
	}
	return privatedb.ReadOnly(file)
}

// Authenticate the handle and deadline with the revision. The database
// columns are just indexes for compare-and-swap and bounded retention.
type cachedRevision struct {
	ID      string
	Expires int64
	Data    json.RawMessage
}

func (c *contextCache) load(ctx context.Context, id string) (*cachedRevision, error) {
	store, err := openContextCache(false)
	if err != nil {
		return nil, err
	}
	defer store.Close()
	var sealed []byte
	var expires int64
	err = store.QueryRowContext(ctx, `SELECT data, expires FROM snapshots
		WHERE slot=? AND token=? AND expires>? AND typeof(data)='blob' AND length(data)<=?`,
		c.slot, fingerprint(id), time.Now().UnixNano(), maxBytes+256).Scan(&sealed, &expires)
	if err != nil {
		return nil, err
	}
	aead, err := privatefile.Cipher(contextKey, false)
	if err != nil {
		return nil, err
	}
	data, err := aead.Open(nil, nil, sealed, c.target)
	var record cachedRevision
	if err != nil || json.Unmarshal(data, &record) != nil || record.ID != id || record.Expires != expires || expires <= time.Now().UnixNano() {
		return nil, catalog.ErrBaseline
	}
	return &record, nil
}

func (p *Policy) saveContext(ctx context.Context, prev *cachedRevision, id string, data []byte) error {
	c := p.cache
	store, err := openContextCache(true)
	if err != nil {
		return err
	}
	defer store.Close()
	aead, err := privatefile.Cipher(contextKey, prev == nil)
	if err != nil {
		return err
	}
	expires := time.Now().Add(c.ttl)
	if p.expiresAt != nil && p.expiresAt.Before(expires) {
		expires = *p.expiresAt
	}
	raw, err := json.Marshal(cachedRevision{id, expires.UnixNano(), data})
	if err != nil {
		return err
	}
	sealed := aead.Seal(nil, nil, raw, c.target)
	tx, err := store.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Lock only for publication. Two processes advancing the same baseline
	// cannot both win. A fresh snapshot explicitly replaces the old slot.
	if prev != nil {
		res, err := tx.ExecContext(ctx, `DELETE FROM snapshots WHERE slot=? AND token=? AND expires=?`,
			c.slot, fingerprint(prev.ID), prev.Expires)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return catalog.ErrBaseline
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO snapshots(slot,token,expires,data) VALUES(?,?,?,?)",
		c.slot, fingerprint(id), expires.UnixNano(), sealed); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM snapshots WHERE expires<=?", time.Now().UnixNano()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM snapshots WHERE rowid IN (
		SELECT rowid FROM snapshots ORDER BY rowid DESC LIMIT -1 OFFSET ?)`, maxCachedContexts); err != nil {
		return err
	}
	if !p.contextCurrent(ctx) || !time.Now().Before(expires) || prev != nil && prev.Expires <= time.Now().UnixNano() {
		return catalog.ErrBaseline
	}
	return tx.Commit()
}
