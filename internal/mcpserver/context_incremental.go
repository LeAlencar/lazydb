package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"sync/atomic"
	"time"

	"github.com/lealencar/lazydb/internal/catalog"
)

type sessionSnapshot struct {
	catalog.Revision
	ID string `json:"snapshot_id"`
}

type sessionDelta struct {
	catalog.Delta
	ID string `json:"snapshot_id,omitempty"`
}

// Each newTools instance owns one slot for its connection, grant and stdio
// session. Retain bounded JSON, never paths, driver objects or credentials.
type snapshotSlot = atomic.Pointer[savedSnapshot]

type savedSnapshot struct {
	id   string
	data []byte
}

func (t tools) incremental(ctx context.Context, args contextArgs, depth int) (any, error) {
	invalid := toolError(catalog.ErrBaseline.Error())
	if !t.policy.contextCurrent(ctx) {
		return nil, invalid
	}
	var before *catalog.Revision
	var cached *cachedRevision
	persistent := t.policy != nil && t.policy.cache != nil
	prev := t.baseline.Load()
	if args.Since != "" {
		var data []byte
		if persistent {
			var err error
			cached, err = t.policy.cache.load(ctx, args.Since)
			if err != nil {
				return nil, invalid
			}
			data = cached.Data
		} else if prev != nil && prev.id == args.Since {
			data = prev.data
		} else {
			return nil, invalid
		}
		before = new(catalog.Revision)
		if json.Unmarshal(data, before) != nil {
			return nil, invalid
		}
		// A catalog grant is intersected with live visibility on every
		// request. Never disclose even an old name outside that intersection.
		if view, ok := t.pool.(*policyCatalog); ok {
			for _, table := range before.Tables {
				if !view.visible[table.Name] {
					return nil, invalid
				}
				for _, key := range table.Keys {
					if !view.visible[catalog.Name{Schema: key.Schema, Table: key.Table}] {
						return nil, invalid
					}
				}
			}
		}
	}
	now, delta, err := catalog.Refresh(ctx, t.pool, args.Schema, args.Table, depth, args.Limit, before)
	if errors.Is(err, catalog.ErrBaseline) {
		return nil, invalid
	}
	if err != nil {
		return nil, errCatalog.causedBy(err)
	}
	if !t.policy.contextCurrent(ctx) || cached != nil && cached.Expires <= time.Now().UnixNano() {
		return nil, invalid
	}
	if delta != nil && (!args.Snapshot || delta.Partial) {
		return sessionDelta{Delta: *delta}, nil
	}
	if persistent && (now.Partial || now.Truncated) {
		// A partial cold start must not evict a usable shared baseline.
		return now.Snapshot, nil
	}
	id := rand.Text()
	limit, tooLarge := t.policy.resultLimit(0)
	data, err := json.Marshal(now)
	if err != nil || int64(len(data)) > limit {
		return nil, tooLarge
	}
	var result any = sessionSnapshot{now, id}
	if delta != nil {
		result = sessionDelta{*delta, id}
	}
	// Leave the previous handle usable after an oversized response, failed
	// request or concurrent refresh of the same baseline.
	encoded, err := json.Marshal(result)
	if err != nil || int64(len(encoded)) > limit {
		return nil, tooLarge
	}
	if persistent {
		if err := t.policy.saveContext(ctx, cached, id, data); err != nil {
			if errors.Is(err, catalog.ErrBaseline) {
				return nil, invalid
			}
			return nil, errContextCache.causedBy(err)
		}
	} else if t.policy.interrupted(ctx) != nil || !t.baseline.CompareAndSwap(prev, &savedSnapshot{id, data}) {
		return nil, invalid
	}
	return result, nil
}
