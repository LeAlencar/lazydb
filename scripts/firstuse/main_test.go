package main

import (
	"os"
	"strings"
	"testing"
)

// Fill the blank template in memory only. These are synthetic boundary cases.
func syntheticSheet(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../../docs/first-use/observations.csv")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 26 {
		t.Fatal("expected five slots of five tasks")
	}
	first := []string{
		"yes,solo,30000,2,1,3,,,",
		"yes,solo,30001,0,0,4,,,",
		"yes,help,,1,0,5,,,",
		"yes,miss,,0,0,,,,",
		"yes,skip,,,,,,,",
	}
	for i, line := range lines[1:] {
		prefix, blank := strings.CutSuffix(strings.TrimSuffix(line, "\r"), ",,,,,,,,,")
		if !blank {
			t.Fatal("the observation template must contain no responses")
		}
		answer := []string{
			first[i/5],
			",solo,,0,0,,,,",
			",skip,,,,,,,",
			",miss,,1,1,2,1,0,1",
			",unsafe,,1,0,4,,,",
		}[i%5]
		lines[i+1] = prefix + "," + answer
	}
	return strings.Join(lines, "\n")
}

func TestFirstUseAggregate(t *testing.T) {
	s, err := readSheet(strings.NewReader(syntheticSheet(t)))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	s.report(&out)
	got := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{
		"within 30 s: 1/5. Unaided median (ms): 30000.5 (n=2)",
		"A 2 1 1 1 0 3 1 4 (3)",
		"C 0 0 0 5 0 0 0 n/a (0)",
		"E 0 0 0 0 5 5 0 4 (5)",
		"fields 5, rows 0, transfer 5",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "30001") || strings.Contains(got, "yes") {
		t.Fatal("report included raw input")
	}
}

func TestFirstUseWithholdsSingleTime(t *testing.T) {
	sheet := strings.Replace(syntheticSheet(t), "solo,30000,", "miss,,", 1)
	sheet = strings.Replace(sheet, "miss,,1,1,2,1,0,1", "solo,,1,1,2,1,1,1", 1)
	s, err := readSheet(strings.NewReader(sheet))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	s.report(&out)
	if strings.Contains(out.String(), "30001") || !strings.Contains(out.String(), "withheld (n=1)") || s.task[3].solo != 1 {
		t.Fatal("expected one withheld time and one correct scope prediction")
	}
}

func TestFirstUseRejectsInvalidSheets(t *testing.T) {
	sheet := syntheticSheet(t)
	for _, test := range []struct{ old, replacement string }{
		{"1,A,yes", "1,A,"}, {"1,A,yes", "1,A,no"},
		{"2,B", "1,B"}, {"30001", ""}, {"help,,", "help,9,"},
		{"2,1,3", "2,3,3"}, {"2,1,3", "2,1,6"},
		{"1,0,1", "1,1,1"}, {"1,0,1", "1,,1"},
		{"B,,solo", "B,,unsafe"}, {"skip,,", "skip,1,"},
		{"5,E", "5,E,private-note"},
	} {
		input := strings.Replace(sheet, test.old, test.replacement, 1)
		if _, err := readSheet(strings.NewReader(input)); err == nil || strings.Contains(err.Error(), "private-note") {
			t.Errorf("expected private validation failure for %q", test.replacement)
		}
	}
	for _, input := range []string{sheet[:strings.LastIndex(sheet, "\n")], sheet + "\n" + sheet} {
		if _, err := readSheet(strings.NewReader(input)); err == nil {
			t.Fatal("accepted missing or extra records")
		}
	}
}
