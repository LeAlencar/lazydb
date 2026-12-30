package cli

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/lealencar/lazydb/internal/render"
)

func (p printer) executeBatch(ctx context.Context, o options, t *boundReport, result *batchResult, jobs []batchJob) error {
	open := os.OpenRoot
	if result.Deliver {
		open = export.OpenDeliveryDirectory
	}
	parent, err := open(o.outputDir)
	if err != nil {
		return errors.New("--output-dir must name an existing directory, without links for delivery")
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
	result.run(ctx, o.timeout, func(ctx context.Context, i int) (batchOutput, string, error) {
		if progress {
			fmt.Fprintf(p.err, "[%d/%d] Exporting %s\n", i+1, len(jobs), render.Cell(jobs[i].profile.Name))
		}
		output, stage, err := jobs[i].export(ctx, root, i, t, o)
		if s := output.Receipt; s != nil {
			for n, path := range s.Files {
				s.Files[n] = prefix + path
			}
		}
		if progress {
			status := "failed during " + stage
			if s := output.Receipt; s != nil {
				status = db.RowCountLabel(s.RowCount)
			} else if d := output.Delivery; d != nil {
				status = db.RowCountLabel(d.RowCount) + " · ZIP verified"
			}
			fmt.Fprintf(p.err, "[%d/%d] %s · %s\n", i+1, len(jobs), render.Cell(jobs[i].profile.Name), status)
		}
		return output, stage, err
	})
	if err := result.writeManifest(file, o.maskArgs, jobs); err != nil {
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

func (r *batchResult) run(ctx context.Context, timeout time.Duration, run func(context.Context, int) (batchOutput, string, error)) {
	r.eachTarget(ctx, timeout, func(child context.Context, i int) {
		item := &r.Targets[i]
		output, stage, err := run(child, i)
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
			item.Status, item.batchOutput = "succeeded", output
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

func (job batchJob) export(ctx context.Context, root *os.Root, index int, t *boundReport, o options) (batchOutput, string, error) {
	pool, stage, err := job.open(ctx)
	if err != nil {
		return batchOutput{}, stage, err
	}
	defer pool.Close()
	if job.profile.SSH != nil {
		stop := context.AfterFunc(ctx, pool.Close)
		defer stop()
	}

	// Client and profile names are display metadata, never path components.
	dir := fmt.Sprintf("target-%03d", index+1)
	if err := root.Mkdir(dir, 0700); err != nil {
		return batchOutput{}, "directory", err
	}
	output, err := job.write(ctx, pool, root, dir, t, o)
	if err != nil {
		// The exporter discards only its own files. Remove an empty
		// directory, never recursively remove a replaced destination.
		root.Remove(dir)
		return batchOutput{}, "export", templateRunError(ctx, err)
	}
	return output, "", nil
}

func (job batchJob) write(ctx context.Context, pool db.Backend, root *os.Root, dir string, t *boundReport, o options) (batchOutput, error) {
	sql := t.SQL(pool.Driver())
	if !o.batch.deliver {
		o.setReportNames(directoryPrefix(dir), t.Name)
	}
	opts := o.reportOptions()
	opts.Theme, opts.Mask, opts.Args = job.theme, job.mask, slices.Clone(t.args)
	if o.batch.deliver {
		target, err := root.OpenRoot(dir)
		if err != nil {
			return batchOutput{}, err
		}
		defer target.Close()
		d := export.DeliveryOptions{Formats: o.outputFormats, RequiredMasks: o.deliveryMasks, Report: opts}
		r, err := export.DeliverFiles(ctx, pool, sql, d, target)
		if err != nil {
			return batchOutput{}, err
		}
		return batchOutput{Delivery: &r, ReceiptPath: filepath.Join(target.Name(), "receipt.json")}, nil
	}
	opts.Root = root
	summary, err := export.Report(ctx, pool, sql, opts)
	if err != nil {
		return batchOutput{}, err
	}
	return batchOutput{Receipt: &summary}, nil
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
	if r.Deliver {
		fmt.Fprint(w, " · one verified ZIP per target")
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
		if d := item.Delivery; d != nil {
			fmt.Fprintf(w, " · %s · verified ZIP · SHA-256 %s\n  %s\n  Private receipt %s", db.RowCountLabel(d.RowCount), d.SHA256, render.Cell(d.ZIP), render.Cell(item.ReceiptPath))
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
