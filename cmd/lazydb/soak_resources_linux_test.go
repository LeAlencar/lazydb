package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

type soakUsage struct {
	RSSKiB, FDs, Threads int64
}

// Leave room for race instrumentation and Go heap growth. Compare only
// equivalent single-tab screens for retention after closing a workspace.
var (
	soakLimit  = soakUsage{RSSKiB: 256 * 1024, FDs: 64, Threads: 32}
	soakGrowth = soakUsage{RSSKiB: 64 * 1024, FDs: 8, Threads: 8}
)

func (u soakUsage) exceeds(limit soakUsage) bool {
	return u.RSSKiB > limit.RSSKiB || u.FDs > limit.FDs || u.Threads > limit.Threads
}

func (u soakUsage) plus(delta soakUsage) soakUsage {
	return soakUsage{u.RSSKiB + delta.RSSKiB, u.FDs + delta.FDs, u.Threads + delta.Threads}
}

func readSoakUsage(pid int) (soakUsage, error) {
	dir := fmt.Sprintf("/proc/%d/", pid)
	status, err := os.ReadFile(dir + "status")
	if err != nil {
		return soakUsage{}, err
	}
	fds, err := os.ReadDir(dir + "fd")
	if err != nil {
		return soakUsage{}, err
	}
	u := soakUsage{FDs: int64(len(fds))}
	for line := range strings.Lines(string(status)) {
		switch {
		case strings.HasPrefix(line, "VmRSS:"):
			fmt.Sscanf(line, "VmRSS: %d kB", &u.RSSKiB)
		case strings.HasPrefix(line, "Threads:"):
			fmt.Sscanf(line, "Threads: %d", &u.Threads)
		}
	}
	if u.RSSKiB <= 0 || u.FDs <= 0 || u.Threads <= 0 {
		return u, fmt.Errorf("missing process metrics for pid %d: %+v", pid, u)
	}
	return u, nil
}

type soakStats struct {
	peak, baseline, steady soakUsage
}

func (s *soakStats) observe(u soakUsage, closed bool) error {
	s.peak.RSSKiB = max(s.peak.RSSKiB, u.RSSKiB)
	s.peak.FDs = max(s.peak.FDs, u.FDs)
	s.peak.Threads = max(s.peak.Threads, u.Threads)
	if u.exceeds(soakLimit) {
		return fmt.Errorf("usage %+v exceeds limit %+v", u, soakLimit)
	}
	if !closed {
		return nil
	}
	s.steady = u
	if s.baseline == (soakUsage{}) {
		s.baseline = u
	}
	if u.exceeds(s.baseline.plus(soakGrowth)) {
		return fmt.Errorf("post-close usage %+v exceeds baseline %+v plus allowance %+v", u, s.baseline, soakGrowth)
	}
	return nil
}

func TestTerminalSoakLimits(t *testing.T) {
	for _, extra := range []soakUsage{{RSSKiB: 1}, {FDs: 1}, {Threads: 1}} {
		var s soakStats
		base := soakUsage{40960, 6, 8}
		if err := s.observe(base, true); err != nil {
			t.Fatal(err)
		}
		if err := s.observe(soakLimit, false); err != nil || s.peak != soakLimit || s.steady != base {
			t.Fatalf("transient peak affected settled samples: %+v, %v", s, err)
		}
		next := base.plus(soakGrowth)
		if err := s.observe(next, true); err != nil || s.baseline != base || s.steady != next {
			t.Fatalf("unexpected growth at limit: %+v, %v", s, err)
		}
		if err := s.observe(next.plus(extra), true); err == nil {
			t.Fatalf("missed retained growth by %+v", extra)
		}
		if err := s.observe(soakLimit.plus(extra), false); err == nil {
			t.Fatalf("missed excessive peak by %+v", extra)
		}
	}
}
