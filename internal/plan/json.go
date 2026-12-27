package plan

import (
	"context"
	"encoding/json"

	"github.com/lealencar/lazydb/internal/db"
)

// Estimate keeps the engine's operator tree separate from terminal formatting.
type Estimate struct {
	Driver    string          `json:"driver"`
	Plan      json.RawMessage `json:"plan"`
	Truncated bool            `json:"truncated"`
}

// InspectJSON returns SQLite's ordered roots or PostgreSQL's native documents.
func InspectJSON(ctx context.Context, b db.Backend, statement string) (Estimate, error) {
	result, err := read(ctx, b, statement, true)
	if err != nil {
		return Estimate{}, err
	}
	estimate := Estimate{Driver: b.Driver(), Truncated: result.Truncated}
	if estimate.Driver == "sqlite" {
		roots, err := sqliteTree(result)
		if err != nil {
			return Estimate{}, err
		}
		estimate.Plan, err = json.Marshal(roots)
		return estimate, err
	}

	// PostgreSQL returns a single JSON cell. Check its shape but keep the
	// original numbers and every engine-specific field, including nested Plans.
	if len(result.Rows) != 1 || len(result.Rows[0]) != 1 || result.IsNull(0, 0) || result.Truncated {
		return Estimate{}, errMalformed
	}
	estimate.Plan = json.RawMessage(result.Rows[0][0])
	var docs []struct {
		Plan struct {
			NodeType string `json:"Node Type"`
		}
	}
	if json.Unmarshal(estimate.Plan, &docs) != nil || len(docs) == 0 {
		return Estimate{}, errMalformed
	}
	for _, doc := range docs {
		if doc.Plan.NodeType == "" {
			return Estimate{}, errMalformed
		}
	}
	return estimate, nil
}
