package export

// Metadata is shared with MCP. Keep it independent of paths, SQL, parameters,
// labels and cell contents. Column indexes refer to the common output order.
type Metadata struct {
	Scope           string `json:"scope"`
	Completeness    string `json:"completeness"`
	Limit           int    `json:"limit"`
	MaxBytes        int64  `json:"max_bytes,omitempty"`
	InputTruncated  *bool  `json:"input_truncated,omitempty"`
	OutputTruncated bool   `json:"output_truncated"`
	MaskedColumns   []int  `json:"masked_columns"`
}

const (
	queryResult  = "query_result"
	suppliedRows = "supplied_rows"
)

// Resolve the mask against the output schema once, including for empty
// results. The receipt records matches in column order, never selectors.
func (m *Metadata) resolveMask(mask Mask, columns []string) ([]bool, error) {
	m.MaskedColumns = []int{}
	if len(mask.names) == 0 {
		return nil, nil
	}
	hide, err := mask.Match(columns)
	if err != nil {
		return nil, err
	}
	for i, masked := range hide {
		if masked {
			m.MaskedColumns = append(m.MaskedColumns, i)
		}
	}
	return hide, nil
}

func (s *Summary) finishMetadata(m Metadata) {
	s.Truncated = m.OutputTruncated || (m.InputTruncated != nil && *m.InputTruncated)
	switch {
	case s.Truncated:
		m.Completeness = "incomplete"
	case m.Scope == suppliedRows && m.InputTruncated == nil:
		m.Completeness = "unknown"
	default:
		m.Completeness = "complete"
	}
	s.Metadata = &m
}
