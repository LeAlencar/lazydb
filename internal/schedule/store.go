package schedule

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/errcode"
)

const (
	maxState    = 256 << 10
	maxReceipts = 30
)

var (
	errStore   = errors.New("cannot access private schedule state beside config.json")
	errMissing = errors.New("unknown schedule, see schedule list")
	errBusy    = errcode.Busy.New("schedule is busy or cannot be locked")
)

type state struct {
	Name        string     `json:"name"`
	Definition  Definition `json:"definition"`
	Fingerprint string     `json:"fingerprint"`
	EnabledAt   time.Time  `json:"enabled_at"`
	Paused      bool       `json:"paused"`
	Receipts    []Receipt  `json:"receipts"`
	Outcomes
}

// Keep just enough information to show the last success and failure even
// after high-frequency schedules have rotated the detailed receipts.
type Outcomes struct {
	LastSuccess *time.Time `json:"last_success,omitempty"`
	LastFailure *Failure   `json:"last_failure,omitempty"`
}

type Failure struct {
	ScheduledAt time.Time `json:"scheduled_at"`
	Status      string    `json:"status"`
}

func (o *Outcomes) record(r Receipt) {
	switch r.Status {
	case "claimed":
		// A process might still be running. Its outcome is unknown.
	case "success":
		o.LastSuccess = r.ScheduledAt
	default:
		o.LastFailure = &Failure{ScheduledAt: *r.ScheduledAt, Status: r.Status}
	}
}

func privateRoot(dir string) (*os.Root, error) {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || !private(info) {
		return nil, errStore
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errStore
	}
	if opened, err := root.Stat("."); err != nil || !os.SameFile(info, opened) || !private(opened) {
		root.Close()
		return nil, errStore
	}
	return root, nil
}

func schedules(create bool) (*os.Root, error) {
	path, err := config.Path()
	if err != nil {
		return nil, errStore
	}
	dir := filepath.Join(filepath.Dir(path), "schedules")
	if create {
		if os.MkdirAll(dir, 0700) != nil {
			return nil, errStore
		}
	} else if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return nil, errMissing
	}
	return privateRoot(dir)
}

// Keep the lock on a stable inode across state replacements and removals.
// The OS releases it even when the runner is killed.
func lock(root *os.Root, name string) (*os.File, error) {
	path := name + ".lock"
	info, err := root.Lstat(path)
	if !errors.Is(err, os.ErrNotExist) && (err != nil || !info.Mode().IsRegular() || !private(info)) {
		return nil, errStore
	}
	f, err := root.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, errStore
	}
	opened, err := f.Stat()
	current, statErr := root.Lstat(path)
	if err != nil || statErr != nil || !opened.Mode().IsRegular() || !private(opened) || !os.SameFile(opened, current) {
		f.Close()
		return nil, errStore
	}
	if tryLock(f) != nil {
		f.Close()
		return nil, errBusy
	}
	return f, nil
}

func load(root *os.Root, name string) (*state, error) {
	path := name + ".json"
	info, err := root.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errMissing
	}
	if err != nil || !info.Mode().IsRegular() || !private(info) || info.Size() > maxState {
		return nil, errStore
	}
	f, err := root.Open(path)
	if err != nil {
		return nil, errStore
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		return nil, errStore
	}
	var s state
	raw, err := io.ReadAll(io.LimitReader(f, maxState+1))
	if err != nil || len(raw) > maxState || json.Unmarshal(raw, &s) != nil || s.Name != name ||
		s.EnabledAt.IsZero() || len(s.Receipts) > maxReceipts || s.Receipts == nil {
		return nil, errStore
	}
	// Fail closed on duplicate fields and unknown or incomplete records.
	if encoded, err := json.Marshal(s); err != nil || !bytes.Equal(encoded, raw) {
		return nil, errStore
	}
	// Older daily schedules have only receipts. Derive the summaries after
	// checking the original bytes, without writing during inspection.
	for i := len(s.Receipts) - 1; i >= 0; i-- {
		if s.Receipts[i].ScheduledAt == nil {
			return nil, errStore
		}
		s.record(s.Receipts[i])
	}
	return &s, nil
}

func (s *state) save(root *os.Root) error {
	data, err := json.Marshal(s)
	// Very wide masked results may reach the byte cap before the count cap.
	for len(data) > maxState && len(s.Receipts) > 1 {
		s.Receipts = s.Receipts[:len(s.Receipts)-1]
		data, err = json.Marshal(s)
	}
	if err != nil || len(data) > maxState {
		return errStore
	}
	tmp := ".schedule-" + rand.Text()
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errStore
	}
	defer root.Remove(tmp)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil || root.Rename(tmp, s.Name+".json") != nil {
		return errStore
	}
	return nil
}

type Status struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Outcomes
}

func (s *state) status() Status {
	status := Status{Name: s.Name, Status: "enabled", Outcomes: s.Outcomes}
	if s.Paused {
		status.Status = "paused"
	}
	return status
}

func List() ([]Status, error) {
	list := []Status{}
	err := visit(context.Background(), func(s *state) error {
		list = append(list, s.status())
		return nil
	})
	if err != nil {
		return nil, err
	}
	return list, nil
}

func visit(ctx context.Context, fn func(*state) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := schedules(false)
	if errors.Is(err, errMissing) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return errStore
	}
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !config.ValidReportName(name) {
			continue
		}
		s, err := load(root, name)
		if err != nil {
			return err
		}
		if err := fn(s); err != nil {
			return err
		}
	}
	return ctx.Err()
}
