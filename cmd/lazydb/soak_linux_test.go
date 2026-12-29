package main

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"syscall"
	"testing"
	"time"
)

var (
	soakCycles = flag.Int("soak-cycles", 2, "terminal soak cycles in one demo process (2–10000)")
	soakSeed   = flag.Uint64("soak-seed", 331, "terminal soak seed for result navigation and sizes")
)

const soakStall = 10 * time.Second

type terminalSoak struct {
	*demoTerminal
	watchdog *time.Timer
	stats    soakStats
	cycle    int
	step     string
}

func TestTerminalSoak(t *testing.T) {
	if *soakCycles < 2 || *soakCycles > 10000 {
		t.Fatal("-soak-cycles must be between 2 and 10000")
	}
	timeout := 10*time.Second + time.Duration(*soakCycles)*5*time.Second
	// Leave time to reap the child and report the failure before go test
	// terminates the entire package, even with a shorter outer timeout.
	if deadline, ok := t.Deadline(); ok {
		timeout = min(timeout, time.Until(deadline)-time.Second)
	}
	start := time.Now()
	s := terminalSoak{step: "startup"}
	defer func() {
		t.Logf("seed=%d cycles=%d cycle=%d step=%s runtime=%s timeout=%s stall=%s peak=%+v baseline=%+v steady=%+v limit=%+v growth_limit=%+v",
			*soakSeed, *soakCycles, s.cycle, s.step, time.Since(start), timeout, soakStall,
			s.stats.peak, s.stats.baseline, s.stats.steady, soakLimit, soakGrowth)
	}()
	s.demoTerminal = startTerminalWithTimeout(t, timeout, "--demo")
	s.watchdog = time.AfterFunc(soakStall, s.cancel)
	defer s.watchdog.Stop()
	s.expect("READ ONLY", "demo / main.orders", "› 101", "211.25", "ctrl+k palette")

	// Keep a distinct result and cursor alive in the first workspace.
	s.key("reference query", ":\x12"+soakSQL("SELECT id+1000 AS ref FROM orders ORDER BY id LIMIT 2"),
		"Results 2/2", "1101", "1102", "ctrl+o browse")
	s.key("select reference", "\x0fj", "› Results", "› 1102", "row 2/2", "esc edit")

	rng := rand.New(rand.NewPCG(*soakSeed, 331))
	for i := 1; i <= *soakCycles; i++ {
		s.cycle = i
		s.round(rng)
	}
	s.begin("quit")
	s.quit()
	// wait4 includes short-lived memory peaks between samples and during exit.
	rss := int64(s.cmd.ProcessState.SysUsage().(*syscall.Rusage).Maxrss)
	s.stats.peak.RSSKiB = max(s.stats.peak.RSSKiB, rss)
	if s.stats.peak.exceeds(soakLimit) {
		t.Fatalf("lifetime peak %+v exceeds limit %+v", s.stats.peak, soakLimit)
	}
}

func (s *terminalSoak) begin(step string) {
	s.step = step
	s.watchdog.Reset(soakStall)
}

// Bracketed paste followed by F5 avoids rendering one frame per character
// under the race detector.
func soakSQL(sql string) string {
	return "\x1b[200~" + sql + "\x1b[201~\x1b[15~"
}

func (s *terminalSoak) key(step, keys string, cues ...string) {
	s.t.Helper()
	s.begin(step)
	s.send(keys)
	s.expect(cues...)
	s.sample(false)
}

func (s *terminalSoak) sample(closed bool) {
	s.t.Helper()
	u, err := readSoakUsage(s.cmd.Process.Pid)
	if err != nil {
		s.t.Fatal(err)
	}
	if err := s.stats.observe(u, closed); err != nil {
		s.t.Fatal(err)
	}
}

func (s *terminalSoak) round(rng *rand.Rand) {
	const ctrlB = "\x02"
	s.key("open tab", ctrlB+"c", "●›2 demo / main.orders", "› 101", "211.25", "ctrl+k palette")
	s.key("palette", "\x0bmain.customers", "Command palette", "› main.customers", "enter open", "READ ONLY")
	s.key("open customers", "\r", "●›2", "main.customers", "› 1 Marina São Paulo", "5 rows", "backspace back")

	// The aggregate cannot return a row until it finishes. Wait for a
	// running request before leaving the tab and cancelling on return.
	const slow = "WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<10000000) SELECT sum(x) FROM n"
	s.key("run aggregate", ":\x12"+soakSQL(slow), "◌›2", "› SQL", "Executing query", "ctrl+x cancel")
	s.key("background query", ctrlB+"1", "●›1 demo / main.orders", "◌ 2", "› Results", "› 1102", "row 2/2", "esc edit")
	s.key("resume query", ctrlB+"2", "◌›2", "main.customers", "› SQL", "Executing query", "ctrl+x cancel")
	s.key("cancel", "\x18", "●›2", "Query cancelled", "› SQL", "F5 run all")
	s.key("clear draft", "\x12", "Clear SQL draft?", "ctrl+y discard")

	// A reply from a cancelled query or an earlier occupant of tab 2
	// cannot satisfy a selection tagged with this cycle.
	tag := fmt.Sprintf("-%05d", s.cycle)
	sql := "SELECT name||'" + tag + "' AS who FROM customers ORDER BY customer_id LIMIT 3"
	s.key("retry", "\x19"+soakSQL(sql), "●›2", "Results 2/2", "Marina"+tag, "João"+tag, "ctrl+o browse")
	s.key("browse", "\x0f", "› Results", "› Marina"+tag, "row 1/3", "esc edit")
	move, selection, position := "j", "› João"+tag, "row 2/3"
	width, height := 32, 12
	if s.cycle > 1 {
		width, height = 32+rng.IntN(17), 12+rng.IntN(7)
		if rng.IntN(2) == 1 {
			move, selection, position = "G", "› Akira"+tag, "row 3/3"
		}
	}
	s.key("select", move, selection, position, "esc edit")
	s.begin("shrink")
	s.resize(width, height)
	s.expect("›2", "› Results", selection, "esc edit")
	s.sample(false)
	s.begin("restore")
	s.resize(80, 24)
	s.expect("EXPLORER", "●›2", "main.customers", "› Results", selection, position, "esc edit")
	s.sample(false)

	s.key("close tab", ctrlB+"x", "Close tab and discard draft?", "y yes")
	s.begin("return to reference")
	s.send("y")
	s.expect("READ ONLY", "demo / main.orders", "› Results", "› 1102", "row 2/2", "esc edit")
	s.sample(true)
}
