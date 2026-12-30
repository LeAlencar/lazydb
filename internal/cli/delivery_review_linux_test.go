package cli

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/lealencar/lazydb/internal/testutil"
)

func TestDeliveryReviewTerminal(t *testing.T) {
	for _, action := range []string{"publish", "discard", "interrupt"} {
		t.Run(action, func(t *testing.T) {
			isolatedCLI(t)
			t.Chdir(testutil.RealTempDir(t))
			path := schemaFile(t, "shop", "CREATE TABLE items(value TEXT); INSERT INTO items VALUES('São <lamp>')")
			saveReportSQL(t, "items", "SELECT value || char(27) || '[2J' AS label, 'hidden' AS secret FROM items")
			master, terminal, err := pty.Open()
			if err != nil {
				t.Fatal(err)
			}
			defer master.Close()
			defer terminal.Close()
			if err := pty.Setsize(terminal, &pty.Winsize{Rows: 12, Cols: 32}); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			args := []string{"--conn=shop", "report", "deliver", "items", "--zip=review.zip", "--mask=secret", "--require-mask=1", "--output-format=csv", "--output-format=html", "--review", "--json"}
			var stdout bytes.Buffer
			result := make(chan int, 1)
			go func() {
				result <- Run(ctx, "test", args, terminal, &stdout, terminal)
				terminal.Close()
			}()
			var screen bytes.Buffer
			buf := make([]byte, 4096)
			var staged []byte
			for {
				n, err := master.Read(buf)
				screen.Write(buf[:n])
				if staged == nil && strings.Contains(screen.String(), "\n> ") {
					files, err := os.ReadDir(".")
					if err != nil || len(files) != 1 || files[0].Name() == "review.zip" {
						t.Fatal(files, err)
					}
					staged, err = os.ReadFile(files[0].Name())
					if err != nil {
						t.Fatal(err)
					}
					switch action {
					case "publish":
						conn, err := sql.Open("sqlite", path)
						if err != nil {
							t.Fatal(err)
						}
						_, err = conn.ExecContext(ctx, "UPDATE items SET value='changed'")
						conn.Close()
						if err != nil {
							t.Fatal(err)
						}
						answer := regexp.MustCompile(`Type (publish [A-Za-z0-9]{6}) to publish`).FindStringSubmatch(screen.String())
						if len(answer) != 2 {
							t.Fatal(screen.String())
						}
						_, err = master.WriteString(answer[1] + "\r")
						if err != nil {
							t.Fatal(err)
						}
					case "discard":
						if _, err := master.WriteString("\r"); err != nil {
							t.Fatal(err)
						}
					case "interrupt":
						cancel()
					}
				}
				if err != nil {
					break
				}
			}
			code := <-result
			for _, expected := range []string{"profile shop", "Complete query result", "1 row", "1 of 2 columns masked", "[1]", "report.csv", "report.html", "bytes", "São", "[REDACTED]", `\u003cthead\u003e`, `\x1b`} {
				if !strings.Contains(screen.String(), expected) {
					t.Fatal(expected, screen.String())
				}
			}
			if staged == nil || strings.ContainsAny(screen.String(), "\x1b<") || strings.Contains(screen.String()+stdout.String(), "hidden") {
				t.Fatal("unsafe review", screen.String())
			}
			if action == "publish" {
				if code != 0 {
					t.Fatal(code, screen.String())
				}
				r, files := readDeliveredZIP(t, stdout.String())
				zipped, err := os.ReadFile(r.ZIP)
				if err != nil || !bytes.Equal(staged, zipped) || !strings.Contains(screen.String(), r.SHA256) {
					t.Fatal("ZIP differs from reviewed bytes", err)
				}
				for _, f := range r.Files {
					if !strings.Contains(screen.String(), f.SHA256) || !strings.Contains(files[f.Name], "São") || strings.Contains(files[f.Name], "changed") {
						t.Fatal("another read or wrong document", f.Name)
					}
				}
			} else if code != 1 || stdout.Len() != 0 {
				t.Fatal("cancellation emitted a receipt", code)
			}
			entries, err := os.ReadDir(".")
			if err != nil || len(entries) > 1 || (len(entries) == 1) != (action == "publish") {
				t.Fatal("unexpected files", entries, err)
			}
		})
	}
}
