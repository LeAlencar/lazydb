package cli

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"os"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/sshtunnel"
	"github.com/spf13/pflag"
)

const maxContextBytes = 1 << 20

var errContextUsage = errors.New("use context [schema] with --snapshot NEW or --since FILE once each, distinct local paths, JSON output and no --budget or --annotations")

func (o options) invalidContextSnapshot(f *pflag.FlagSet, duplicate string) bool {
	return f.Arg(0) != "context" || duplicate != "" || o.format != "" && o.format != "json" ||
		f.Changed("glossary") || f.Changed("budget") || f.Changed("annotations") || o.snapshotPath == o.sincePath ||
		f.Changed("snapshot") && (o.snapshotPath == "" || o.snapshotPath == "-") ||
		f.Changed("since") && (o.sincePath == "" || o.sincePath == "-")
}

// The authenticated payload is the same revision returned on a cold start.
// Neither the resolved target nor a credential-derived digest goes on disk.
func (p printer) incrementalContext(ctx context.Context, pool db.Backend, schema string, o options, ssh *sshtunnel.Config) error {
	invalid := errcode.InvalidInput.Wrap(catalog.ErrBaseline)
	key, err := privateKey("context.key", o.sincePath == "")
	if err != nil {
		if o.sincePath != "" {
			return invalid
		}
		return errors.New("cannot create or read private context.key in the lazydb config directory")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return invalid
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return invalid
	}
	target, err := db.TargetFingerprint(pool, "lazydb/context/v1", o.targetScope(ssh)...)
	if err != nil {
		return invalid
	}
	var before *catalog.Revision
	if o.sincePath != "" {
		sealed, err := readPrivate(o.sincePath, int64(maxContextBytes+aead.Overhead()))
		if err != nil {
			return invalid
		}
		data, err := aead.Open(nil, nil, sealed, target[:])
		before = new(catalog.Revision)
		if err != nil || json.Unmarshal(data, before) != nil {
			return invalid
		}
	}
	now, delta, err := catalog.Refresh(ctx, pool, schema, o.table, o.depth, o.limit, before)
	if errors.Is(err, catalog.ErrBaseline) {
		return invalid
	}
	if err != nil {
		return errcode.Redact(err, "cannot read context, check names and permissions")
	}
	full, err := json.Marshal(now)
	if err != nil || len(full) > maxContextBytes {
		return errcode.InvalidInput.New("context snapshot exceeds 1 MiB, narrow the selection")
	}
	out := full
	if delta != nil {
		out, err = json.Marshal(delta)
		if err != nil || len(out) > maxContextBytes {
			return errcode.InvalidInput.New("context delta exceeds 1 MiB, start a new snapshot")
		}
		p.audit.Result(delta.Count(), delta.Truncated)
	} else {
		p.audit.Result(len(now.Tables), now.Truncated)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if o.snapshotPath != "" && (delta == nil || !delta.Partial) {
		sealed := aead.Seal(nil, nil, full, target[:])
		if err := publishPrivate(ctx, o.snapshotPath, sealed); err != nil {
			if errors.Is(err, os.ErrExist) {
				return errcode.ExportConflict.New("choose a new context snapshot file")
			}
			return errcode.Redact(err, "cannot save private context snapshot")
		}
	}
	_, err = p.out.Write(append(out, '\n'))
	return err
}
