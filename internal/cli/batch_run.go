package cli

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/render"
)

func (p printer) executeBatch(ctx context.Context, o options, t *boundReport, result *batchResult, jobs []batchJob) error {
	parent, err := os.OpenRoot(o.outputDir)
	if err != nil {
		return errors.New("--output-dir must name an existing directory")
	}
	defer parent.Close()
	dir := "batch-" + rand.Text()
	if err := parent.Mkdir(dir, 0700); err != nil {
		return errcode.Redact(err, "cannot create private batch directory")
	}
	root, err := parent.OpenRoot(dir)
	if err != nil {
		parent.Remove(dir)
		return errors.New("cannot open private batch directory")
	}
	// Reserve the manifest before any query. Once started, finalize it even
	// when the operation context is cancelled, after every worker has exited.
	file, err := root.OpenFile("manifest.json", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		root.Close()
		parent.Remove(dir)
		return errors.New("cannot create private batch manifest")
	}
	defer root.Close()
	prefix := directoryPrefix(o.outputDir) + directoryPrefix(dir)
	result.Manifest = prefix + "manifest.json"
	progress := !p.machine && isTerminal(p.err)
	result.run(ctx, o.timeout, func(ctx context.Context, i int) (export.Summary, string, error) {
		if progress {
			fmt.Fprintf(p.err, "[%d/%d] Exporting %s\n", i+1, len(jobs), render.Cell(jobs[i].profile.Name))
		}
		summary, stage, err := jobs[i].export(ctx, root, i, t, o)
		for n, path := range summary.Files {
			summary.Files[n] = prefix + path
		}
		if progress {
			status := db.RowCountLabel(summary.RowCount)
			if err != nil {
				status = "failed during " + stage
			}
			fmt.Fprintf(p.err, "[%d/%d] %s · %s\n", i+1, len(jobs), render.Cell(jobs[i].profile.Name), status)
		}
		return summary, stage, err
	})
	if err := result.writeManifest(file, o.maskArgs); err != nil {
		root.Remove("manifest.json")
		result.Manifest = ""
		return errors.New("cannot save batch manifest, check the returned receipts for completed files")
	}
	return nil
}

// Each worker owns a distinct item until the wait completes. Queue time
// never counts against a target's deadline. A cancelled queue still emits a
// receipt for each unstarted job without touching its credential provider.
func (r *batchResult) eachTarget(ctx context.Context, timeout time.Duration, visit func(context.Context, int)) {
	queue := make(chan int, len(r.Targets))
	for i, item := range r.Targets {
		if item.Status == "planned" {
			queue <- i
		}
	}
	close(queue)
	var wg sync.WaitGroup
	for range min(r.Concurrency, len(queue)) {
		wg.Go(func() {
			for i := range queue {
				item := &r.Targets[i]
				if err := ctx.Err(); err != nil {
					item.Status, item.Stage, item.ErrorCode = "cancelled", "queued", errcode.Classify(err, errcode.Cancelled)
					continue
				}
				child, cancel := context.WithTimeout(ctx, timeout)
				visit(child, i)
				cancel()
			}
		})
	}
	wg.Wait()
}

func (r *batchResult) run(ctx context.Context, timeout time.Duration, run func(context.Context, int) (export.Summary, string, error)) {
	r.eachTarget(ctx, timeout, func(child context.Context, i int) {
		item := &r.Targets[i]
		summary, stage, err := run(child, i)
		if err != nil {
			if child.Err() != nil {
				err = child.Err()
			}
			item.Status, item.Stage = "failed", stage
			item.ErrorCode = errcode.Classify(err, errcode.Failed)
			if item.ErrorCode == errcode.Cancelled {
				item.Status = "cancelled"
			}
		} else {
			item.Status, item.Receipt = "succeeded", &summary
		}
	})
	for _, item := range r.Targets {
		switch item.Status {
		case "succeeded":
			r.Succeeded++
		case "failed", "cancelled":
			r.Failed++
		}
	}
}

func (job batchJob) open(ctx context.Context) (db.Backend, string, error) {
	dsn, err := job.profile.ResolveDSNContext(ctx)
	if err != nil {
		return nil, "profile", profileError(err)
	}
	if dsn == "" {
		return nil, "profile", errcode.InvalidProfile.New("missing profile URL")
	}
	pool, err := db.OpenWithSSH(ctx, dsn, true, job.profile.SSH)
	if err != nil {
		return nil, "connect", databaseError(ctx, err, errcode.ConnectionFailed)
	}
	return pool, "", nil
}

func (job batchJob) export(ctx context.Context, root *os.Root, index int, t *boundReport, o options) (export.Summary, string, error) {
	pool, stage, err := job.open(ctx)
	if err != nil {
		return export.Summary{}, stage, err
	}
	defer pool.Close()
	if job.profile.SSH != nil {
		stop := context.AfterFunc(ctx, pool.Close)
		defer stop()
	}

	// Client and profile names are display metadata, never path components.
	dir := fmt.Sprintf("target-%03d", index+1)
	if err := root.Mkdir(dir, 0700); err != nil {
		return export.Summary{}, "directory", err
	}
	o.setReportNames(directoryPrefix(dir), t.Name)
	opts := o.reportOptions()
	opts.Theme = job.theme
	opts.Root, opts.Mask, opts.Args = root, job.mask, t.args
	summary, err := export.Report(ctx, pool, t.SQL(pool.Driver()), opts)
	if err != nil {
		// The exporter discards only its own files. Remove an empty
		// directory, never recursively remove a replaced destination.
		root.Remove(dir)
		return export.Summary{}, "export", templateRunError(ctx, err)
	}
	return summary, "", nil
}

func (p printer) printBatch(r *batchResult) error {
	if p.machine {
		return json.NewEncoder(p.out).Encode(r)
	}
	w := bufio.NewWriter(p.out)
	if r.DryRun {
		fmt.Fprintln(w, "Dry run · credentials, SQL, mask matches and output availability are unchecked")
	}
	fmt.Fprintf(w, "%s · %s · concurrency %d · timeout %s per target", r.Report, strings.Join(r.Formats, ", "), r.Concurrency, r.Timeout)
	if r.Limit > 0 {
		fmt.Fprintf(w, " · limit %d rows per target", r.Limit)
	}
	if r.RequireComplete {
		fmt.Fprint(w, " · complete results required")
	}
	fmt.Fprintln(w)
	for _, item := range r.Targets {
		label := batchTargetLabel(item.Client, item.Profile, item.Production)
		fmt.Fprintf(w, "%s · %s · masks %d", label, item.Status, item.MaskCount)
		if item.ErrorCode != "" {
			fmt.Fprintf(w, " · %s · %s", item.Stage, item.ErrorCode)
		}
		if s := item.Receipt; s != nil {
			fmt.Fprintf(w, " · %s · %s", db.RowCountLabel(s.RowCount), s.Metadata.Completeness)
			for _, path := range s.Files {
				fmt.Fprintf(w, "\n  %s", render.Cell(path))
			}
		}
		fmt.Fprintln(w)
	}
	if !r.DryRun {
		fmt.Fprintf(w, "%d succeeded · %d failed or cancelled\n", r.Succeeded, r.Failed)
		if r.Manifest != "" {
			fmt.Fprintln(w, "Manifest", render.Cell(r.Manifest))
		}
	}
	return w.Flush()
}

func batchTargetLabel(client, profile string, production bool) string {
	label := render.Cell(profile)
	if client != "" {
		label = render.Cell(client) + " / " + label
	}
	if production {
		label += " (PROD)"
	}
	return label
}
