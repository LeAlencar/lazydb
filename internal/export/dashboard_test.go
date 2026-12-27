package export

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/lealencar/lazydb/internal/db"
)

func TestDashboardCancellation(t *testing.T) {
	for _, stop := range []int{0, 1, 2} {
		ctx, cancel := context.WithCancel(t.Context())
		read := 0
		s := DashboardSection{
			Name: "Orders", Report: "orders", Limit: 1,
			Read: func(ctx context.Context) (*db.QueryResult, error) {
				read++
				if stop == read {
					cancel()
				}
				return &db.QueryResult{Columns: []string{"n"}, Rows: [][]string{{"3"}}}, nil
			},
		}
		if stop == 0 {
			cancel()
		}
		file := filepath.Join(t.TempDir(), "report.html")
		summary, err := Dashboard(ctx, file, "Tests", []DashboardSection{s, s})
		cancel()
		if !errors.Is(err, context.Canceled) || read != stop || len(summary.Files) > 0 || len(summary.Sections) > 0 {
			t.Fatalf("stop %d after %d reads: %+v %v", stop, read, summary, err)
		}
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Fatal("retained canceled dashboard", err)
		}
	}
}

func TestDashboardProtectsReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.html")
	s := DashboardSection{Read: func(ctx context.Context) (*db.QueryResult, error) {
		if err := os.Rename(path, path+".old"); err != nil {
			t.Skip("cannot move open file", err)
		}
		if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
			t.Fatal(err)
		}
		return nil, errors.New("private driver message")
	}}
	_, err := Dashboard(t.Context(), path, "Title", []DashboardSection{s})
	if err == nil {
		t.Fatal("expected failed dashboard")
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "replacement" {
		t.Fatal("removed replacement", err)
	}
}
