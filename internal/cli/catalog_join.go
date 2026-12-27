package cli

import (
	"fmt"
	"strings"

	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/render"
)

func (p printer) joinExamples(result catalog.JoinResult) error {
	var out strings.Builder
	for i, path := range result.Paths {
		if result.Ambiguous {
			if i != 0 {
				out.WriteByte('\n')
			}
			fmt.Fprintf(&out, "Shortest path %d\n", i+1)
		}
		lines, _ := render.SQL(path.SQL, p.width, p.colors, -1, 0)
		out.WriteString(strings.Join(lines, "\n"))
		out.WriteByte('\n')
	}
	if result.Truncated {
		out.WriteString("Additional shortest paths omitted\n")
	}
	_, err := fmt.Fprint(p.out, out.String())
	return err
}
