package config

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/lealencar/lazydb/internal/opmeta"
	"github.com/lealencar/lazydb/internal/secretref"
)

// OPImportProfile is safe for review. Selectors stay in the private input
// and the candidate config, never in the receipt or conflict messages.
type OPImportProfile struct {
	ImportProfile
	Driver   string `json:"driver"`
	Conflict string `json:"conflict,omitempty"`
}

type OPImportReview struct {
	Profiles  []OPImportProfile `json:"profiles"`
	Conflicts int               `json:"conflicts"`
	ReviewID  string            `json:"review_id,omitempty"`
}

type opSelection struct {
	Name       string              `json:"name"`
	Client     *string             `json:"client"`
	Production bool                `json:"production"`
	Item       string              `json:"item"`
	URLField   *string             `json:"url_field"`
	Fields     *secretref.OPFields `json:"fields"`
}

func (s opSelection) entry(vault string) (importEntry, error) {
	entry := importEntry{Name: s.Name, Client: s.Client, Production: s.Production}
	if !opmeta.ValidID(s.Item) || (s.URLField == nil) == (s.Fields == nil) {
		return entry, errors.New("use one item ID and exactly one of url_field or fields")
	}
	item := "op://" + vault + "/" + s.Item
	if s.Fields != nil {
		if s.Fields.Item != "" {
			return entry, errors.New("set item only at the profile level")
		}
		mapping := s.Fields.WithDefaults()
		mapping.Item = item
		entry.OPFields = &mapping
	} else {
		ref := item + "/" + *s.URLField
		entry.SecretRef = &ref
	}
	return entry, nil
}

// PlanOPImport never looks up metadata. A conflicting plan returns every
// public row for correction, but no candidate or review ID.
func (cfg *Config) PlanOPImport(raw []byte) (*Config, OPImportReview, error) {
	var selection struct {
		Version  int               `json:"version"`
		Vault    string            `json:"vault"`
		Profiles []json.RawMessage `json:"profiles"`
	}
	if len(raw) > MaxImportBytes || !decodeImportJSON(raw, &selection, true) || selection.Version != 1 ||
		!opmeta.ValidID(selection.Vault) || len(selection.Profiles) == 0 {
		return nil, OPImportReview{}, fmt.Errorf("use version 1, a vault ID and 1–%d selected profiles with unique lowercase fields and no nulls", MaxImportProfiles)
	}
	batch, err := cfg.newImportBatch()
	if err != nil {
		return nil, OPImportReview{}, err
	}
	review := OPImportReview{Profiles: make([]OPImportProfile, len(selection.Profiles))}
	seen := make(map[string]bool)
	for i, data := range selection.Profiles {
		var s opSelection
		if !decodeImportFields(data, &s) {
			return nil, OPImportReview{}, fmt.Errorf("profiles[%d]: expected name, item, url_field or fields, optional production and client", i)
		}
		entry, err := s.entry(selection.Vault)
		if err != nil {
			return nil, OPImportReview{}, fmt.Errorf("profiles[%d]: %w", i, err)
		}
		c, public, err := entry.connection()
		if err != nil {
			return nil, OPImportReview{}, fmt.Errorf("profiles[%d]: %w", i, err)
		}
		row := OPImportProfile{ImportProfile: public, Driver: c.OPFields.Driver}
		if c.SecretRef != "" {
			row.Driver = "from_url"
		}
		key := strings.ToLower(s.Item)
		if seen[key] {
			row.Conflict = "item selected more than once"
		} else if err := batch.add(c, public.Client); err != nil {
			row.Conflict = err.Error()
		}
		seen[key] = true
		if row.Conflict != "" {
			review.Conflicts++
		}
		review.Profiles[i] = row
	}
	if review.Conflicts != 0 {
		return nil, review, nil
	}

	// Bind the exact selection (including hidden paths), expanded defaults
	// and public destination names/memberships. Never hash saved credentials.
	h := sha256.New()
	fmt.Fprintf(h, "lazydb import-op v1\n%x\n", sha256.Sum256(raw))
	for _, c := range cfg.Connections {
		fmt.Fprintf(h, "profile %q %t\n", c.Name, c.Production)
	}
	for _, client := range cfg.Clients {
		fmt.Fprintf(h, "client %q %q\n", client.Name, client.Profiles)
	}
	for _, c := range batch.next.Connections[len(cfg.Connections):] {
		fmt.Fprintf(h, "mapping %q\n", c.OPFields)
	}
	review.ReviewID = fmt.Sprintf("%x", h.Sum(nil))
	return batch.next, review, nil
}
