package config

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"strings"

	"github.com/lealencar/lazydb/internal/opmeta"
	"github.com/lealencar/lazydb/internal/secretref"
)

// OPImportProfile is safe for review. Selectors stay in the private input
// and the candidate config, never in the receipt or conflict messages.
type OPImportProfile struct {
	ImportProfile
	Driver     string         `json:"driver"`
	Alias      string         `json:"alias,omitempty"`
	MaskCounts map[string]int `json:"mask_counts,omitempty"`
	Conflict   string         `json:"conflict,omitempty"`
}

type OPImportReview struct {
	ClientAction string            `json:"client_action,omitempty"`
	Profiles     []OPImportProfile `json:"profiles"`
	Conflicts    int               `json:"conflicts"`
	ReviewID     string            `json:"review_id,omitempty"`
}

type opClient struct {
	Name   string `json:"name"`
	Create *bool  `json:"create"`
}

// Stage only the destination alias map. Other clients stay unchanged.
func (b *importBatch) stageOPClient(client opClient) (ClientAliases, string, error) {
	if !ValidPublicName(client.Name) || client.Create == nil {
		return nil, "", errors.New("client needs a public name and explicit boolean create")
	}
	i, exists := b.clients[client.Name]
	if *client.Create {
		if exists {
			return nil, "", errors.New("client already exists, review with create set to false to extend it")
		}
		aliases := ClientAliases{}
		b.clients[client.Name] = len(b.next.Clients)
		b.next.Clients = append(b.next.Clients, Client{Name: client.Name, Aliases: aliases})
		return aliases, "create", nil
	}
	if !exists {
		return nil, "", errors.New("unknown client, review with create set to true to create it")
	}
	aliases := ClientAliases{}
	maps.Copy(aliases, b.next.Clients[i].Aliases)
	b.next.Clients[i].Aliases = aliases
	return aliases, "extend", nil
}

// An existing URL or separate-field profile can refer to the same item.
// Compare IDs, never titles, even when importing under a different name.
func savedOPItems(connections []Connection, vault string) map[string]bool {
	items := make(map[string]bool)
	for _, c := range connections {
		path := c.OPFields.Item
		if path == "" {
			path = string(c.SecretRef)
		}
		ref, ok := strings.CutPrefix(path, "op://")
		if !ok {
			continue
		}
		v, rest, _ := strings.Cut(ref, "/")
		item, _, _ := strings.Cut(rest, "/")
		if strings.EqualFold(vault, v) {
			items[strings.ToLower(item)] = true
		}
	}
	return items
}

type opSelection struct {
	Alias       *string             `json:"alias"`
	ReportMasks reportMasks         `json:"required_report_masks"`
	Name        string              `json:"name"`
	Client      *string             `json:"client"`
	Production  bool                `json:"production"`
	Item        string              `json:"item"`
	URLField    *string             `json:"url_field"`
	Fields      *secretref.OPFields `json:"fields"`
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
		Client   *opClient         `json:"client"`
		Profiles []json.RawMessage `json:"profiles"`
	}
	if len(raw) > MaxImportBytes || !decodeImportJSON(raw, &selection, true) ||
		!(selection.Version == 1 && selection.Client == nil || selection.Version == 2 && selection.Client != nil) ||
		!opmeta.ValidID(selection.Vault) || len(selection.Profiles) == 0 {
		return nil, OPImportReview{}, fmt.Errorf("use version 1 or version 2 with client, a vault ID and 1–%d profiles with unique fields and no nulls", MaxImportProfiles)
	}
	batch, err := cfg.newImportBatch()
	if err != nil {
		return nil, OPImportReview{}, err
	}
	review := OPImportReview{Profiles: make([]OPImportProfile, len(selection.Profiles))}
	var aliases ClientAliases
	var existing map[string]bool
	if selection.Client != nil {
		aliases, review.ClientAction, err = batch.stageOPClient(*selection.Client)
		if err != nil {
			return nil, OPImportReview{}, err
		}
		existing = savedOPItems(cfg.Connections, selection.Vault)
	}
	seen := make(map[string]bool)
	for i, data := range selection.Profiles {
		var s opSelection
		if selection.Client != nil {
			if !decodeImportFields(data, &s) || s.Client != nil || s.Alias == nil || !shortAlias.MatchString(*s.Alias) || !ValidPublicName(*s.Alias) {
				return nil, OPImportReview{}, fmt.Errorf("profiles[%d]: use a short public alias, optional required_report_masks and only the top-level client", i)
			}
			s.Client = &selection.Client.Name
		} else if !decodeImportFields(data, &s) || s.Alias != nil || s.ReportMasks.byReport != nil {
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
		if s.Alias != nil {
			row.Alias = *s.Alias
			c.ReportMasks = s.ReportMasks
			if c.ReportMasks.byReport != nil {
				row.MaskCounts = make(map[string]int)
				for name, labels := range *c.ReportMasks.byReport {
					row.MaskCounts[name] = len(labels)
				}
			}
		}
		key := strings.ToLower(s.Item)
		switch {
		case seen[key]:
			row.Conflict = "item selected more than once"
		case existing[key]:
			row.Conflict = "item already imported"
		case aliases != nil && (aliases[row.Alias] != "" || batch.names[public.Client+"/"+row.Alias]):
			row.Conflict = "alias conflicts with another alias or saved name"
		default:
			if err := batch.add(c, public.Client); err != nil {
				row.Conflict = err.Error()
			} else if aliases != nil {
				aliases[row.Alias] = c.Name
			}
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

	if err := batch.next.ValidateClients(); err != nil {
		return nil, OPImportReview{}, errors.New("invalid client or alias assignment")
	}

	// Bind the exact selection (including hidden paths), expanded defaults
	// and public destination names/memberships. Never hash saved credentials.
	h := sha256.New()
	fmt.Fprintf(h, "lazydb import-op v%d\n%x\n", selection.Version, sha256.Sum256(raw))
	if selection.Client != nil {
		// Encode maps deterministically. Only bind public settings, never
		// connection strings, secret values or snippets.
		enc := json.NewEncoder(h)
		enc.Encode(cfg.Clients)
		enc.Encode(cfg.ActiveConnIndex)
		for _, c := range cfg.Connections {
			enc.Encode(c.ReportMasks)
			enc.Encode(c.OPFields)
			enc.Encode(c.SecretRef)
		}
	}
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

// BindConfigRevision also catches unrelated edits between CLI invocations
// without publishing a digest of stored credentials.
func (r *OPImportReview) BindConfigRevision() error {
	if r.ClientAction == "" || r.ReviewID == "" {
		return nil
	}
	path, err := Path()
	if err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("cannot check config.json revision")
	}
	revision := fmt.Sprintf("%s %d %d", r.ReviewID, info.Size(), info.ModTime().UnixNano())
	r.ReviewID = fmt.Sprintf("%x", sha256.Sum256([]byte(revision)))
	return nil
}

// SaveOPImport checks the snapshot again after staging the entire new file.
// A canceled or stale apply must discard the temporary file.
func (cfg *Config) SaveOPImport(ctx context.Context, next *Config) error {
	path, err := Path()
	if err != nil {
		return err
	}
	return saveToPath(path, next, func() error {
		current, err := LoadForImport()
		if err != nil || !reflect.DeepEqual(current, cfg) {
			return errors.New("config.json changed during import")
		}
		return ctx.Err()
	})
}
