package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"time"
)

// Keep the authorization record immutable during use. The monitor can still
// detect revocation by exact comparison while any number of calls settle.
type grantAccount struct {
	name    string
	scope   string
	limits  GrantBudget
	expires time.Time
}

func (g Grant) account() *grantAccount {
	if g.Budget == nil {
		return nil
	}
	// Revocation must leave the balance readable for the operator.
	g.Status, g.Remaining = "active", nil
	return &grantAccount{g.ID + ".usage", fingerprint(g), *g.Budget, g.ExpiresAt}
}

// The checksum binds the counters to this grant and detects torn writes.
// The private directory and its owner remain trusted, as for the grant itself.
func (a *grantAccount) encode(left GrantBudget) []byte {
	sum := fingerprint(struct {
		Scope string
		Left  GrantBudget
	}{a.scope, left})
	data, _ := json.Marshal(struct {
		Left GrantBudget `json:"left"`
		Sum  string      `json:"checksum"`
	}{left, sum})
	return data
}

// Publish the grant only after its private balance exists. No other path
// creates this file, even if it is missing on a subsequent startup.
func (a *grantAccount) create(root *os.Root) error {
	f, err := root.OpenFile(a.name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errGrantStore
	}
	if _, err = f.Write(a.encode(a.limits)); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		root.Remove(a.name)
		return errGrantStore
	}
	return nil
}

// Lock the stable file itself across each short read/modify/sync. Never hold
// the lock while awaiting approval, executing SQL or writing export files.
// A crash leaves a conservative reservation or a record that fails validation.
func (a *grantAccount) update(ctx context.Context, change func(*GrantBudget) error) (left GrantBudget, err error) {
	root, err := grantRoot(false)
	if err != nil {
		return left, errGrantStore
	}
	defer root.Close()
	info, err := root.Lstat(a.name)
	if err != nil || !info.Mode().IsRegular() || !grantPrivate(info) {
		return left, errGrantStore
	}
	f, err := root.OpenFile(a.name, os.O_RDWR, 0)
	if err != nil {
		return left, errGrantStore
	}
	defer func() {
		if f.Close() != nil {
			err = errGrantStore
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	for {
		locked, err := tryGrantLock(f)
		if err != nil || ctx.Err() != nil {
			return left, errGrantStore
		}
		if locked {
			break
		}
		select {
		case <-ctx.Done():
			return left, errGrantStore
		case <-time.After(5 * time.Millisecond):
		}
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || !grantPrivate(opened) {
		return left, errGrantStore
	}
	live, err := root.Lstat(a.name)
	if err != nil || !os.SameFile(live, opened) {
		return left, errGrantStore
	}
	var record struct{ Left GrantBudget }
	data, err := io.ReadAll(io.LimitReader(f, maxGrantSize+1))
	if err != nil || len(data) > maxGrantSize || json.Unmarshal(data, &record) != nil ||
		!record.Left.within(a.limits) || !bytes.Equal(data, a.encode(record.Left)) {
		return left, errGrantStore
	}
	left = record.Left
	if change != nil && change(&left) != nil || !left.within(a.limits) {
		return left, errGrantStore
	}
	if left != record.Left {
		data = a.encode(left)
		if _, err := f.WriteAt(data, 0); err != nil || f.Truncate(int64(len(data))) != nil || f.Sync() != nil {
			return left, errGrantStore
		}
	}
	return left, nil
}

func (b GrantBudget) within(max GrantBudget) bool {
	return b.Calls >= 0 && b.Calls <= max.Calls && b.Rows >= 0 && b.Rows <= max.Rows &&
		b.Bytes >= 0 && b.Bytes <= max.Bytes && b.Exports >= 0 && b.Exports <= max.Exports
}
