package incremental

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/reporttemplate"
)

// Request is short-lived. Only Plan and the normal export receipt are public.
type Request struct {
	Profile   config.Connection
	Window    *reporttemplate.Window
	Mask      export.Mask
	Suggested bool
	Lower     string
	Reset     bool
	CSV       string
	Limit     int
}

type Plan struct {
	DryRun        bool   `json:"dry_run"`
	Mode          string `json:"mode"`
	BoundType     string `json:"bound_type"`
	Interval      string `json:"interval"`
	MaskCount     int    `json:"mask_count"`
	MaskSuggested bool   `json:"mask_suggested"`
	Limit         int    `json:"limit"`
}

var (
	ErrInput   = errors.New("invalid incremental window")
	errChanged = errors.New("report definition, masks or target changed, review before using --reset --yes with an explicit --lower")
	errProfile = errcode.InvalidProfile.New("cannot resolve incremental report target")
	errPublish = errors.New("cannot finalize incremental CSV, check the output before retrying")
)

// Compare resolved URLs and routes, even for a profile backed by a provider.
// For local databases, a relative path or an in-place file replacement can
// otherwise silently point the same URL at an unrelated database.
func targetID(profile config.Connection, dsn string) (string, error) {
	parts := []string{dsn}
	if ssh := profile.SSH; ssh != nil {
		parts = append(parts, ssh.User, ssh.Address(), ssh.KnownHosts)
	}
	scheme, encoded, _ := strings.Cut(dsn, ":")
	if strings.EqualFold(scheme, "sqlite") || strings.EqualFold(scheme, "duckdb") {
		path, err := url.PathUnescape(strings.TrimPrefix(encoded, "//"))
		if err != nil || path == "" {
			return "", errProfile
		}
		if strings.HasPrefix(path, "/") && filepath.VolumeName(path[1:]) != "" {
			path = path[1:]
		}
		path, err = filepath.Abs(path)
		if err != nil {
			return "", errProfile
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return "", errProfile
		}
		id, err := fileID(path, info)
		if err != nil {
			return "", err
		}
		parts = append(parts, path, id)
	}
	return digest(parts...), nil
}

func (r Request) Run(ctx context.Context, dryRun bool) (Plan, export.Summary, error) {
	return r.run(ctx, dryRun, checkpoint.save)
}

func (r Request) run(ctx context.Context, dryRun bool, commit func(checkpoint, context.Context, *os.Root, string) error) (Plan, export.Summary, error) {
	var result export.Summary
	r.Mask = r.Mask.WithRequired(r.Profile.RequiredReportMasks(r.Window.Name))
	if r.Suggested {
		r.Mask = r.Mask.WithSuggestions()
	}
	plan := Plan{DryRun: dryRun, Mode: "initial", BoundType: r.Window.Kind, Interval: "[lower,upper)",
		Limit: r.Limit, MaskCount: r.Mask.SelectorCount(), MaskSuggested: r.Suggested}
	scope := digest(r.Profile.Name, r.Window.Name, r.Window.ParameterDigest)
	masks := r.Mask.Labels()
	slices.Sort(masks)
	next := checkpoint{Upper: r.Window.Upper, Definition: digest(r.Window.SourceHash(), digest(masks...), strconv.FormatBool(r.Suggested))}
	if err := ctx.Err(); err != nil {
		return plan, result, err
	}
	root, err := openStore(!dryRun)
	if err != nil {
		return plan, result, err
	}
	if root != nil {
		defer root.Close()
	}
	if !dryRun {
		guard, err := lock(root, scope)
		if err != nil {
			return plan, result, err
		}
		defer guard.Close()
	}
	previous, err := load(root, scope)
	if err != nil {
		return plan, result, err
	}
	switch {
	case r.Reset:
		if previous == nil || r.Lower == "" {
			return plan, result, fmt.Errorf("%w: --reset requires an existing checkpoint and --lower", ErrInput)
		}
		plan.Mode = "reset"
	case previous != nil:
		if previous.Definition != next.Definition {
			return plan, result, errChanged
		}
		if r.Lower != "" {
			return plan, result, fmt.Errorf("%w: checkpoint exists, omit --lower to resume or review before --reset --yes", ErrInput)
		}
		plan.Mode, r.Lower = "resume", previous.Upper
	}
	args, err := r.Window.Args(r.Lower)
	if err != nil {
		return plan, result, fmt.Errorf("%w: %v", ErrInput, err)
	}
	if dryRun {
		return plan, result, ctx.Err()
	}
	dsn, err := r.Profile.ResolveDSNContext(ctx)
	if err != nil || dsn == "" {
		return plan, result, errProfile
	}
	next.Target, err = targetID(r.Profile, dsn)
	if err != nil {
		return plan, result, err
	}
	if previous != nil && !r.Reset && previous.Target != next.Target {
		return plan, result, errChanged
	}
	result, err = r.publish(ctx, root, dsn, args)
	if err != nil {
		return plan, result, err
	}
	// From here onward a complete CSV may be visible, even if the process
	// dies or the checkpoint write fails. Never roll it back after commit.
	if err := ctx.Err(); err != nil {
		return plan, result, err
	}
	if err := commit(next, ctx, root, scope); err != nil {
		if errors.Is(err, errState) {
			err = errors.New("CSV published but checkpoint not advanced, review the file before retrying")
		}
		return plan, result, err
	}
	return plan, result, nil
}

func (r Request) publish(ctx context.Context, store *os.Root, dsn string, args []any) (export.Summary, error) {
	var empty export.Summary
	dir, name := filepath.Split(r.CSV)
	if dir == "" {
		dir = "."
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return empty, errPublish
	}
	defer root.Close()
	// Never let a checkpoint overwrite a CSV published into its own store.
	stateDir, err := store.Stat(".")
	outputDir, statErr := root.Stat(".")
	if err != nil || statErr != nil || os.SameFile(stateDir, outputDir) {
		return empty, errPublish
	}
	if _, err := root.Lstat(name); err == nil {
		return empty, errcode.ExportConflict.New("report destination already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return empty, errPublish
	}
	pool, err := db.OpenWithSSH(ctx, dsn, true, r.Profile.SSH)
	if err != nil {
		return empty, errcode.Classify(err, errcode.ConnectionFailed).New("cannot open incremental report target")
	}
	defer pool.Close()
	if r.Profile.SSH != nil {
		stop := context.AfterFunc(ctx, pool.Close)
		defer stop()
	}
	var pending export.PendingReport
	opts := export.Options{Root: root, CSV: ".lazydb-" + rand.Text(), Pending: &pending, Sync: true, Args: args, Limit: r.Limit, Mask: r.Mask}
	result, err := export.Report(ctx, pool, r.Window.SQL(pool.Driver()), opts)
	if err != nil {
		return empty, errcode.Redact(err, "incremental export failed, check read-only SQL, masks and output")
	}
	if result.Truncated || result.Metadata == nil || result.Metadata.Completeness != "complete" {
		pending.Discard()
		return empty, errors.New("incremental report truncated, retry the entire window without --limit")
	}
	if err := ctx.Err(); err != nil {
		pending.Discard()
		return empty, err
	}
	err = pending.Link(name)
	cleanup := pending.Discard()
	if errors.Is(err, os.ErrExist) {
		return empty, errcode.ExportConflict.New("report destination already exists")
	}
	if err != nil || cleanup != nil || syncDir(root) != nil {
		return empty, errPublish
	}
	// A long export may outlive a rename of the destination directory.
	current, err := os.Stat(dir)
	if err != nil || !os.SameFile(outputDir, current) {
		return empty, errPublish
	}
	result.Metadata.MaxBytes = 0 // Pending counts bytes but sets no user budget.
	result.Files = []string{r.CSV}
	return result, nil
}
