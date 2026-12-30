package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/rowdata"
)

const environmentLimit = 200

var environmentSides = [2]string{"From", "To"}

type environmentTarget struct {
	id, driver, database, host, schema string
}

type environmentRequest struct {
	profiles [2]config.Connection
	targets  [2]environmentTarget
	sql      string // empty for catalog reads
	keys     []string
	mask     export.Mask
}

type environmentReply struct {
	targets   [2]environmentTarget
	schema    catalog.SchemaDiff
	data      *rowdata.Diff
	counts    [2]int
	truncated [2]bool
	err       error
}

func (m *Model) readEnvironments() tea.Cmd {
	p := m.environments
	for _, c := range p.req.profiles {
		i, err := m.cfg.Find(c.Name)
		if err != nil || m.cfg.Connections[i] != c {
			p.explain("Profiles changed. Choose both profiles again.")
			return nil
		}
	}
	ctx, cancel := context.WithCancel(m.session)
	p.cancel = cancel
	req, open := p.req, m.open
	return request(ctx, 15*time.Second, func(ctx context.Context) tea.Msg {
		var reply environmentReply
		reply.err = req.read(ctx, open, &reply)
		if ctx.Err() != nil {
			reply.err = ctx.Err()
		}
		return reply
	})
}

// Resolve both names before either data read. Keep only fingerprints across
// review, so a rotated provider or environment variable requires a new review.
func (req environmentRequest) read(ctx context.Context, open openBackend, out *environmentReply) error {
	var dsns [2]string
	for i, c := range req.profiles {
		dsn, err := c.ResolveDSNContext(ctx)
		if err != nil || dsn == "" {
			return fmt.Errorf("%s: cannot resolve profile", environmentSides[i])
		}
		if req.sql != "" && dsnID(dsn) != req.targets[i].id {
			return fmt.Errorf("%s: target changed. Compare schemas again", environmentSides[i])
		}
		dsns[i] = dsn
	}
	var schemas [2]catalog.Schema
	var rows [2]*db.QueryResult
	for i, c := range req.profiles {
		// Close a pool before opening the next. Keep driver details, raw
		// values and provider errors out of the UI, even on partial failure.
		err := func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			b, err := open(ctx, dsns[i], true, c.SSH)
			if err != nil {
				return errors.New("cannot open profile")
			}
			closePool := sync.OnceFunc(b.Close)
			defer closePool()
			if c.SSH != nil {
				stop := context.AfterFunc(ctx, closePool)
				defer stop()
			}
			target := environmentTarget{dsnID(dsns[i]), b.Driver(), b.Database(), b.Host(), b.DefaultSchema()}
			out.targets[i] = target
			if err := ctx.Err(); err != nil {
				return err
			}
			if req.sql == "" {
				schemas[i], err = catalog.ReadSchema(ctx, b, c.Name)
				if err != nil {
					return errors.New("cannot read catalog")
				}
			} else {
				if target != req.targets[i] {
					return errors.New("target changed. Compare schemas again")
				}
				rows[i], err = export.ReadBounded(ctx, b, req.sql, environmentLimit, export.Mask{})
				if err != nil {
					return errors.New("cannot read rows. Check SQL, permissions and size limits")
				}
				out.counts[i] = len(rows[i].Rows)
				out.truncated[i] = rows[i].Truncated
			}
			return nil
		}()
		if err != nil {
			return fmt.Errorf("%s: %w", environmentSides[i], err)
		}
	}
	if req.sql == "" {
		var err error
		out.schema, err = catalog.CompareSchemas(ctx, schemas[0], schemas[1])
		return err
	}
	diff, err := rowdata.Compare(ctx, rows[0], rows[1], req.keys, 0)
	if err != nil {
		return err
	}
	if _, err = req.mask.RedactDiff(diff); err != nil {
		return err
	}
	out.data = diff
	return nil
}

func (m *Model) receiveEnvironment(msg environmentReply) {
	p := m.environments
	if p == nil || p.cancel == nil {
		return
	}
	p.cancel()
	p.cancel = nil
	p.offset = 0
	if msg.err != nil {
		// Never let a repeated Ctrl+Y retry a failed read.
		if p.step == envReview {
			p.step = envKeys
		}
		p.explain(msg.err.Error())
		for i, truncated := range msg.truncated {
			if truncated {
				p.detail = append(p.detail, environmentSides[i]+" truncated")
			}
		}
		return
	}
	if msg.data == nil {
		p.req.targets, p.schema = msg.targets, msg.schema
		for i, c := range p.req.profiles {
			// Use the browser's guards, including aliases and guarded tabs.
			guarded, _ := m.targetGuards(msg.targets[i].id, &c)
			p.production[i] = c.Production || guarded
		}
		if msg.targets[0].id == msg.targets[1].id && (p.production[0] || p.production[1]) {
			p.production = [2]bool{true, true}
		}
		p.step, p.cursor = envSchema, 0
		return
	}
	p.step, p.counts = envResults, msg.counts
	p.result = resultComparison{}
	for _, label := range msg.data.Columns {
		p.result.keys = append(p.result.keys, slices.Contains(msg.data.Key, label))
	}
	p.result.showDiff(msg.data)
}
