// Package opmeta lists public 1Password choices for the connection form and CLI.
// It never invokes op read or resolves a connection.
package opmeta

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const (
	maxBytes   = 2 << 20
	MaxChoices = 4096
)

// Choice is the only part of a provider response passed to the UI.
type Choice struct {
	ID, Label string
}

var (
	idPattern    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
	ErrMissing   = errors.New("op CLI not found")
	ErrTooLarge  = errors.New("1Password response too large")
	ErrInvalid   = errors.New("invalid 1Password metadata")
	ErrAmbiguous = errors.New("ambiguous 1Password IDs")
	ErrAccess    = errors.New("check 1Password sign-in and access")
)

// ValidID accepts one ID, never a flag or a path.
func ValidID(id string) bool { return idPattern.MatchString(id) }

// Databases limits discovery at the provider to one category in one vault.
func Databases(ctx context.Context, vault string) ([]Choice, error) {
	if !ValidID(vault) {
		return nil, ErrInvalid
	}
	return lookup(ctx, vault, "", "item", "list", "--vault", vault, "--categories", "Database")
}

// List returns vaults, the items of a selected vault, or the fields of a selected item.
func List(ctx context.Context, vault, item string) ([]Choice, error) {
	args := []string{"vault", "list"}
	if vault != "" && !ValidID(vault) || item != "" && (vault == "" || !ValidID(item)) {
		return nil, ErrInvalid
	}
	switch {
	case item != "":
		args = []string{"item", "get", item, "--vault", vault}
	case vault != "":
		args = []string{"item", "list", "--vault", vault}
	}
	return lookup(ctx, vault, item, args...)
}

func lookup(ctx context.Context, vault, item string, args ...string) ([]Choice, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "op", append(args, "--format=json")...)
	cmd.Env = append(cmd.Environ(), "OP_BIOMETRIC_UNLOCK_ENABLED=false", "OP_CACHE=false", "OP_DEBUG=false")
	cmd.WaitDelay = 250 * time.Millisecond
	// Leave stdin and stderr disconnected. In particular, never forward
	// provider diagnostics or use them to construct an error.
	out := &output{data: make([]byte, 0, maxBytes), cancel: cancel}
	cmd.Stdout = out
	err := cmd.Run()
	defer clear(out.data)
	switch {
	case out.overflow:
		return nil, ErrTooLarge
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(err, exec.ErrNotFound):
		return nil, ErrMissing
	case err != nil:
		return nil, ErrAccess
	}
	return choices(out.data, vault, item)
}

type output struct {
	data     []byte
	cancel   context.CancelFunc
	overflow bool
}

func (o *output) Write(data []byte) (int, error) {
	if len(o.data)+len(data) > maxBytes {
		o.overflow = true
		o.cancel()
		return 0, ErrTooLarge
	}
	o.data = append(o.data, data...)
	return len(data), nil
}

// item get can include values, notes, URLs and provider-generated references.
// Leave those properties undecoded. Always build references from IDs.
type entry struct {
	ID, Name, Title, Label string
	Vault                  struct{ ID string }
}

type entries []entry

// Stop before a compact array of tiny objects expands into a large slice.
// Unmarshal has already checked that data is one complete JSON value.
func (es *entries) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if token, err := dec.Token(); err != nil || token != json.Delim('[') {
		return ErrInvalid
	}
	for dec.More() {
		if len(*es) == MaxChoices {
			return ErrTooLarge
		}
		var e entry
		if dec.Decode(&e) != nil {
			return ErrInvalid
		}
		*es = append(*es, e)
	}
	return nil
}

func choices(data []byte, vault, item string) ([]Choice, error) {
	var list entries
	var err error
	if item != "" {
		var result struct {
			ID     string
			Vault  struct{ ID string }
			Fields entries
		}
		err = json.Unmarshal(data, &result)
		if err == nil && (result.ID != item || result.Vault.ID != vault) {
			return nil, ErrInvalid
		}
		list = result.Fields
	} else {
		err = json.Unmarshal(data, &list)
	}
	if err == ErrTooLarge {
		return nil, ErrTooLarge
	}
	if err != nil {
		return nil, ErrInvalid
	}
	ids := make(map[string]bool, len(list))
	for _, e := range list {
		if !ValidID(e.ID) || e.Vault.ID != "" && e.Vault.ID != vault {
			return nil, ErrInvalid
		}
		id := strings.ToLower(e.ID)
		if ids[id] {
			return nil, ErrAmbiguous
		}
		ids[id] = true
	}
	choices := make([]Choice, 0, len(list))
	for _, e := range list {
		label := e.Name
		if item != "" {
			label = e.Label
		} else if vault != "" {
			label = e.Title
		}
		// op accepts names as well as IDs. Repeated labels are fine, but
		// a label that matches a different choice's ID makes it ambiguous.
		if ids[strings.ToLower(label)] && !strings.EqualFold(label, e.ID) {
			return nil, ErrAmbiguous
		}
		if len(label) > 256 || strings.TrimSpace(label) == "" || strings.Contains(label, "://") ||
			strings.Contains(label, "=") || strings.IndexFunc(label, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			label = e.ID
		}
		choices = append(choices, Choice{ID: e.ID, Label: label})
	}
	return choices, nil
}
