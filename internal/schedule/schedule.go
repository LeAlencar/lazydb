package schedule

import (
	"errors"
	"os"
	"time"

	"github.com/lealencar/lazydb/internal/config"
)

// Review does not open a database or resolve a credential. Only enable
// creates state. Subsequent operations use the private copy of the inputs.
func Review(name, path string, now time.Time, enable bool) (Plan, error) {
	if path == "" && !enable {
		s, err := read(name)
		if err != nil {
			return Plan{}, err
		}
		p, err := s.prepare(now)
		if err != nil {
			return Plan{}, err
		}
		p.plan.Status = s.status().Status
		return p.plan, nil
	}
	d, err := readPlan(path)
	if err != nil {
		return Plan{}, err
	}
	p, err := d.prepare(name, now)
	if err != nil {
		return Plan{}, err
	}
	dest, err := privateRoot(d.Directory)
	if err != nil {
		return Plan{}, errDestination
	}
	dest.Close()
	if !enable {
		return p.plan, nil
	}
	err = edit(name, true, func(root *os.Root, s *state) error {
		s.Definition, s.Fingerprint, s.EnabledAt = d, p.fingerprint, now.UTC()
		p.plan.Status = "enabled"
		return s.save(root)
	})
	return p.plan, err
}

func edit(name string, create bool, fn func(*os.Root, *state) error) error {
	if !config.ValidReportName(name) {
		return errPlan
	}
	root, err := schedules(create)
	if err != nil {
		return err
	}
	defer root.Close()
	if _, err := root.Lstat(name + ".json"); !create && errors.Is(err, os.ErrNotExist) {
		return errMissing
	}
	file, err := lock(root, name)
	if err != nil {
		return err
	}
	defer file.Close()
	s, err := load(root, name)
	if create {
		if err == nil {
			return errors.New("schedule already exists, choose a new name or remove it first")
		}
		if errors.Is(err, errMissing) {
			s, err = &state{Name: name, Receipts: []Receipt{}}, nil
		}
	}
	if err != nil {
		return err
	}
	return fn(root, s)
}

// EnabledAt advances on resume. A clock rollback must not put an already
// claimed occurrence back in the plan.
func (s *state) since() time.Time {
	if len(s.Receipts) > 0 && s.Receipts[0].ScheduledAt.After(s.EnabledAt) {
		return *s.Receipts[0].ScheduledAt
	}
	return s.EnabledAt
}

func (s *state) prepare(now time.Time) (*prepared, error) {
	if since := s.since(); since.After(now) {
		now = since
	}
	p, err := s.Definition.prepare(s.Name, now)
	if err != nil {
		return nil, err
	}
	if p.fingerprint != s.Fingerprint {
		return nil, errChanged
	}
	return p, nil
}

func Change(name, action string, now time.Time) (Status, error) {
	var result Status
	err := edit(name, false, func(root *os.Root, s *state) error {
		switch action {
		case "remove":
			if root.Remove(name+".json") != nil {
				return errStore
			}
			result = Status{Name: name, Status: "removed"}
			return nil
		case "pause":
			s.Paused = true
		case "resume":
			if !s.Paused {
				return errors.New("only a paused schedule can be resumed")
			}
			if _, err := s.prepare(now); err != nil {
				return err
			}
			s.Paused, s.EnabledAt = false, now.UTC()
		default:
			return errors.New("expected pause, resume or remove")
		}
		result = s.status()
		return s.save(root)
	})
	return result, err
}

func Receipts(name string) ([]Receipt, error) {
	s, err := read(name)
	if err != nil {
		return nil, err
	}
	return s.Receipts, nil
}

func read(name string) (*state, error) {
	if !config.ValidReportName(name) {
		return nil, errMissing
	}
	root, err := schedules(false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return load(root, name)
}
