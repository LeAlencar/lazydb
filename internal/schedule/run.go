package schedule

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/export"
)

// Receipts contain only fixed outcomes, times, counts and column indexes.
// Do not persist driver errors, SQL, labels, arguments or file paths.
type Receipt struct {
	Profile       string           `json:"-"` // For the CLI's hashed audit target only.
	Name          string           `json:"name"`
	Status        string           `json:"status"`
	ScheduledAt   *time.Time       `json:"scheduled_at,omitempty"`
	StartedAt     *time.Time       `json:"started_at,omitempty"`
	FirstMissedAt *time.Time       `json:"first_missed_at,omitempty"`
	RowCount      *int             `json:"row_count,omitempty"`
	Metadata      *export.Metadata `json:"metadata,omitempty"`
}

func Run(ctx context.Context, name string, now time.Time) (Receipt, error) {
	return run(ctx, name, now, (*state).execute)
}

func run(ctx context.Context, name string, now time.Time, execute func(*state, context.Context, time.Time, time.Time) (export.Summary, string)) (Receipt, error) {
	var r Receipt
	err := edit(name, false, func(root *os.Root, s *state) error {
		r.Name = name
		if s.Paused {
			r.Status = "paused"
			return nil
		}
		clock, err := s.Definition.clock()
		if err != nil {
			return err
		}
		timeout, err := s.Definition.timeout()
		if err != nil {
			return err
		}
		// Allow late polling only on the same civil day. No backlog, no
		// catch-up for paused periods and no replay after a clock rollback.
		slot := clock.due(now)
		if slot.IsZero() || !slot.After(s.EnabledAt) {
			r.Status = "not_due"
			return nil
		}
		if len(s.Receipts) > 0 {
			last := s.Receipts[0].ScheduledAt
			// Identify an intended civil minute independently of its offset.
			const localMinute = "2006-01-02T15:04"
			if !slot.After(*last) || slot.Format(localMinute) <= last.Format(localMinute) {
				r.Status = "already_attempted"
				return nil
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// Commit the claim before any external action. Even a process exit
		// between export and recording success must never trigger a retry.
		started := now.UTC()
		r.Status, r.ScheduledAt, r.StartedAt = "claimed", &slot, &started
		if next := clock.next(s.since()); len(next) > 0 && next[0].Before(slot) {
			r.FirstMissedAt = &next[0]
		}
		r.Profile = s.Definition.Profile
		s.Receipts = append([]Receipt{r}, s.Receipts...)
		s.Receipts = s.Receipts[:min(len(s.Receipts), maxReceipts)]
		if err := s.save(root); err != nil {
			return err
		}

		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		result, status := execute(s, ctx, now, slot)
		r.Status = status
		if status == "success" {
			r.RowCount, r.Metadata = &result.RowCount, result.Metadata
		} else if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			r.Status = "timeout"
		} else if ctx.Err() != nil {
			r.Status = "canceled"
		}
		s.Receipts[0] = r
		s.record(r)
		if err := s.save(root); err != nil {
			return err
		}
		if r.Status != "success" {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			switch r.Status {
			case "conflict":
				return errcode.ExportConflict.New("scheduled report destination already exists")
			case "profile_failed":
				return errcode.InvalidProfile.New("cannot resolve the scheduled profile")
			case "connection_failed":
				return errcode.ConnectionFailed.New("cannot open the scheduled profile")
			default:
				return errors.New("scheduled report failed (" + r.Status + "), see schedule receipts")
			}
		}
		return nil
	})
	return r, err
}

func (s *state) execute(ctx context.Context, now, slot time.Time) (export.Summary, string) {
	layout := time.DateOnly
	if s.Definition.Cron != "" {
		layout += "-1504"
	}
	p, err := s.prepare(now)
	if err != nil || p.setOutputs(s.Name+"-"+slot.Format(layout)) != nil {
		return export.Summary{}, "invalid_plan"
	}
	root, err := privateRoot(p.plan.Directory)
	if err != nil {
		return export.Summary{}, "destination_failed"
	}
	defer root.Close()
	p.options.Root = root
	dsn, err := p.profile.ResolveDSNContext(ctx)
	if err != nil || dsn == "" {
		return export.Summary{}, "profile_failed"
	}
	pool, err := db.OpenWithSSH(ctx, dsn, true, p.profile.SSH)
	if err != nil {
		return export.Summary{}, "connection_failed"
	}
	defer pool.Close()
	if p.profile.SSH != nil {
		stop := context.AfterFunc(ctx, pool.Close)
		defer stop()
	}
	result, err := export.Report(ctx, pool, p.template.SQL(pool.Driver()), p.options)
	if errors.Is(err, os.ErrExist) {
		return export.Summary{}, "conflict"
	}
	if err != nil {
		return export.Summary{}, "export_failed"
	}
	return result, "success"
}
