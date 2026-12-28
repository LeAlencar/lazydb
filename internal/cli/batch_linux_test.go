package cli

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/creack/pty"
)

func TestBatchProgress(t *testing.T) {
	reportMaskProfiles(t)
	saveReportSQL(t, "orders", "SELECT 'private_email' AS email, 'private_tag' AS tag")
	master, terminal, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	var out bytes.Buffer
	args := []string{"batch", "report", "orders", "--clients", "acme,beta", "--concurrency", "2",
		"--output-dir", t.TempDir(), "--output-format", "csv", "--format", "table"}
	code := Run(t.Context(), "test", args, nil, &out, terminal)
	terminal.Close()
	screen, _ := io.ReadAll(master) // Closing the slave can end a Linux PTY with EIO.
	if code != 0 || !bytes.Contains(screen, []byte("[1/2] Exporting reader")) || !bytes.Contains(screen, []byte("[2/2] Exporting second")) ||
		strings.Contains(string(screen)+out.String(), "private_") || strings.Contains(out.String(), "Exporting") {
		t.Fatal(code, string(screen), out.String())
	}
}
