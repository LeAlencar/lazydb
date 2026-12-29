package plan

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
)

// Operator indexes one estimate in preorder. Parent is -1 for a root and
// End is the first index after the subtree, so folding never changes identity.
// Fields retains the operator's native attributes, excluding its children.
type Operator struct {
	Parent, End        int
	Name               string
	Fields             map[string]any
	Cost, Rows         json.Number
	HighCost, HighRows bool
}

// Operators projects the existing JSON result for interactive inspection.
// Keep the original numeric text for display, even for very large row counts.
func (e Estimate) Operators(ctx context.Context) ([]Operator, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := CheckDriver(e.Driver); err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(e.Plan))
	decoder.UseNumber()
	var roots []map[string]any
	if decoder.Decode(&roots) != nil || len(roots) == 0 {
		return nil, errMalformed
	}
	name, children := "detail", "children"
	if e.Driver == "postgres" {
		name, children = "Node Type", "Plans"
		for i, doc := range roots {
			roots[i], _ = doc["Plan"].(map[string]any)
		}
	}

	var nodes []Operator
	var peakCost, peakRows float64
	var visit func(map[string]any, int) error
	visit = func(fields map[string]any, parent int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		label, _ := fields[name].(string)
		if strings.TrimSpace(label) == "" {
			return errMalformed
		}
		node := Operator{Parent: parent, Name: label, Fields: fields}
		if e.Driver == "postgres" {
			var err error
			node.Cost, err = metric(fields, "Total Cost", &peakCost)
			if err != nil {
				return err
			}
			node.Rows, err = metric(fields, "Plan Rows", &peakRows)
			if err != nil {
				return err
			}
		}
		index := len(nodes)
		nodes = append(nodes, node)
		delete(fields, name)
		if raw, ok := fields[children]; ok {
			delete(fields, children)
			branches, ok := raw.([]any)
			if !ok {
				return errMalformed
			}
			for _, branch := range branches {
				child, _ := branch.(map[string]any)
				if err := visit(child, index); err != nil {
					return err
				}
			}
		}
		nodes[index].End = len(nodes)
		return nil
	}
	for _, root := range roots {
		if err := visit(root, -1); err != nil {
			return nil, err
		}
	}
	// Compare each metric independently. Inclusive costs cannot be summed
	// and the root need not have the highest estimate (for example, LIMIT).
	for i := range nodes {
		nodes[i].HighCost = highMetric(nodes[i].Cost, peakCost)
		nodes[i].HighRows = highMetric(nodes[i].Rows, peakRows)
	}
	return nodes, nil
}

func metric(fields map[string]any, key string, peak *float64) (json.Number, error) {
	raw, present := fields[key]
	if !present {
		return "", nil
	}
	n, ok := raw.(json.Number)
	value, err := n.Float64()
	if !ok || err != nil || value < 0 {
		return "", errMalformed
	}
	*peak = max(*peak, value)
	return n, nil
}

func highMetric(n json.Number, peak float64) bool {
	if n == "" || peak == 0 {
		return false
	}
	value, _ := n.Float64()
	return value >= peak/2
}
