// Command firstuse tallies the private, fixed-format sheet in docs/first-use.
// It prints no individual records and never publishes the output.
package main

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
)

const (
	header = "slot,task,eligible,outcome,first_ms,turns,recovered,confidence,fields,rows,transfer"
	tasks  = "ABCDE"
	sample = 5
)

type totals struct {
	solo, help, miss, skip, unsafe int
	turns, recovered               int
	confidence                     []int
}

type study struct {
	task      [len(tasks)]totals
	unaidedMS []int
	onTime    int
	scope     [3]int
}

func (s *study) add(index int, row []string) error {
	task := tasks[index]
	t := &s.task[index]
	if (task == 'A' && row[2] != "yes") || (task != 'A' && row[2] != "") {
		return errors.New("confirm eligibility on A only")
	}
	outcome := row[3]
	switch outcome {
	case "skip":
		if strings.Join(row[4:], "") != "" {
			return errors.New("leave measures empty for a skipped task")
		}
		t.skip++
		return nil
	case "solo":
		t.solo++
	case "help":
		t.help++
	case "miss":
		t.miss++
	case "unsafe":
		if task != 'E' {
			return errors.New("unsafe applies only to E")
		}
		t.unsafe++
	default:
		return errors.New("missing or invalid outcome")
	}

	if task == 'A' && outcome == "solo" {
		ms, err := strconv.Atoi(row[4])
		if err != nil || ms <= 0 || ms > 90000 {
			return errors.New("enter unaided first-table time in milliseconds (1–90000)")
		}
		s.unaidedMS = append(s.unaidedMS, ms)
		if ms <= 30000 {
			s.onTime++
		}
	} else if row[4] != "" {
		return errors.New("time applies only to unaided A completions")
	}

	turns, err1 := strconv.ParseUint(row[5], 10, 16)
	recovered, err2 := strconv.ParseUint(row[6], 10, 16)
	if err1 != nil || err2 != nil || recovered > turns {
		return errors.New("check wrong turns and unaided recoveries")
	}
	t.turns += int(turns)
	t.recovered += int(recovered)
	if row[7] != "" {
		n, err := strconv.Atoi(row[7])
		if err != nil || n < 1 || n > 5 {
			return errors.New("confidence must be blank or 1–5")
		}
		t.confidence = append(t.confidence, n)
	}

	if task == 'D' {
		right := 0
		for i, bit := range row[8:] {
			switch bit {
			case "1":
				right++
				s.scope[i]++
			case "0":
			default:
				return errors.New("score each scope component 0 or 1")
			}
		}
		passed := outcome == "solo" || outcome == "help"
		if passed != (right == len(s.scope)) {
			return errors.New("D succeeds only with all three components correct")
		}
	} else if strings.Join(row[8:], "") != "" {
		return errors.New("scope applies only to D")
	}
	return nil
}

func readSheet(in io.Reader) (*study, error) {
	r := csv.NewReader(in)
	names, err := r.Read()
	if err != nil || !slices.Equal(names, strings.Split(header, ",")) {
		return nil, errors.New("use the observations.csv header")
	}
	var s study
	for slot := 1; slot <= sample; slot++ {
		for i, task := range tasks {
			row, err := r.Read()
			if err != nil || row[0] != strconv.Itoa(slot) || row[1] != string(task) {
				return nil, fmt.Errorf("expected slot %d task %c in template order", slot, task)
			}
			if err := s.add(i, row); err != nil {
				return nil, fmt.Errorf("slot %d task %c: %w", slot, task, err)
			}
		}
	}
	if _, err := r.Read(); err != io.EOF {
		return nil, errors.New("unexpected data after the fifth slot")
	}
	return &s, nil
}

func median(values []int) string {
	n := len(values)
	if n == 0 {
		return "n/a"
	}
	if n == 1 {
		return "withheld"
	}
	slices.Sort(values)
	return fmt.Sprintf("%g", float64(values[(n-1)/2]+values[n/2])/2)
}

func (s *study) report(out io.Writer) {
	fmt.Fprintf(out, "Private review (n=%d)\n", sample)
	fmt.Fprintf(out, "Unaided first table within 30 s: %d/%d. Unaided median (ms): %s (n=%d)\n", s.onTime, sample, median(s.unaidedMS), len(s.unaidedMS))
	fmt.Fprintln(out, "Task  solo  help  miss  skip  unsafe  turns  recovered  confidence median (n)")
	for i, t := range s.task {
		fmt.Fprintf(out, "%c %8d %5d %5d %5d %7d %6d %10d %10s (%d)\n", tasks[i], t.solo, t.help, t.miss, t.skip, t.unsafe, t.turns, t.recovered, median(t.confidence), len(t.confidence))
	}
	fmt.Fprintf(out, "Scope correct including help (n=%d): fields %d, rows %d, transfer %d\n", sample-s.task[3].skip, s.scope[0], s.scope[1], s.scope[2])
}

func main() {
	s, err := readSheet(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	s.report(os.Stdout)
}
