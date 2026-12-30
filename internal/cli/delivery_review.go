package cli

import (
	"bufio"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
	"github.com/muesli/cancelreader"
)

const deliveryReviewRule = "--review requires terminal stdin and stderr, CSV or HTML only and at least one masked column. Inspect escaped excerpts of up to 1024 bytes per document. Type the fresh confirmation before --timeout to publish those verified bytes without another query."

func (o options) reviewTarget(pool db.Backend) string {
	switch {
	case o.demo:
		return "demo"
	case o.name != "":
		return "profile " + o.name
	case o.sqlite != "":
		return "SQLite " + o.sqlite
	default:
		return pool.Driver() + " " + pool.Host() + "/" + pool.Database()
	}
}

// Quote arbitrary CSV bytes, including control sequences, invalid UTF-8
// and line breaks. Keep HTML markup inert even in captured transcripts.
func reviewText(s string) string {
	return strings.NewReplacer("<", `\u003c`, ">", `\u003e`, "&", `\u0026`).Replace(strconv.Quote(s))
}

func confirmDelivery(ctx context.Context, in io.Reader, terminal io.Writer, target, report, zip string, r export.DeliveryReview) error {
	input, err := cancelreader.NewReader(in)
	if err != nil {
		return err
	}
	defer input.Close()
	var text strings.Builder
	fmt.Fprintf(&text, "Private delivery review\nTarget %s · Report %s\n", reviewText(target), reviewText(report))
	fmt.Fprintf(&text, "Complete query result · %s · %d of %d columns masked\n", db.RowCountLabel(r.RowCount), len(r.MaskedColumns), r.ColumnCount)
	fmt.Fprintf(&text, "Masked positions (zero-based) %v", r.MaskedColumns[:min(32, len(r.MaskedColumns))])
	if len(r.MaskedColumns) > 32 {
		fmt.Fprintf(&text, " and %d more", len(r.MaskedColumns)-32)
	}
	text.WriteString("\nEscaped excerpts may contain sensitive data. Check labels and values.\n")
	for _, file := range r.Files {
		fmt.Fprintf(&text, "\n%s · %d bytes · SHA-256 %s\n%s", file.Name, file.SizeBytes, file.SHA256, reviewText(file.Excerpt))
		if file.Partial {
			text.WriteString(" (partial excerpt)")
		}
		text.WriteByte('\n')
	}
	fmt.Fprintf(&text, "\nZIP %s · %d bytes · SHA-256 %s\n", reviewText(zip), r.SizeBytes, r.SHA256)
	answer := "publish " + rand.Text()[:6]
	fmt.Fprintf(&text, "Type %s to publish, or press Enter to discard.\n> ", answer)
	if _, err := io.WriteString(terminal, text.String()); err != nil {
		return err
	}
	// Interrupt the pending terminal read on SIGINT or timeout. Wait for
	// cancellation before closing its descriptors.
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		input.Cancel()
		close(done)
	})
	line, err := bufio.NewReader(io.LimitReader(input, 64)).ReadString('\n')
	if !stop() {
		<-done
	}
	if err != nil || strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r") != answer {
		return context.Canceled
	}
	return ctx.Err()
}
