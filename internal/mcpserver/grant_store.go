package mcpserver

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lealencar/lazydb/internal/config"
)

const maxGrantSize = 16 << 10

var errGrantStore = errors.New("cannot read or write the private MCP grants directory")

// Reopen the directory on each authorization check. Renaming or removing
// the directory must invalidate previously loaded grants too.
func grantRoot(create bool) (*os.Root, error) {
	path, err := config.Path()
	if err != nil {
		return nil, errGrantStore
	}
	dir := filepath.Join(filepath.Dir(path), "grants")
	if create {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, errGrantStore
		}
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || !grantPrivate(info) {
		return nil, errGrantStore
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errGrantStore
	}
	if opened, err := root.Stat("."); err != nil || !os.SameFile(info, opened) || !grantPrivate(opened) {
		root.Close()
		return nil, errGrantStore
	}
	return root, nil
}

func grantBytes(root *os.Root, id string) ([]byte, error) {
	if !grantID.MatchString(id) {
		return nil, errGrant
	}
	name := id + ".json"
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || !grantPrivate(info) || info.Size() > maxGrantSize {
		return nil, errGrant
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, errGrant
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) || !grantPrivate(opened) {
		return nil, errGrant
	}
	data, err := io.ReadAll(io.LimitReader(f, maxGrantSize+1))
	if err != nil || len(data) > maxGrantSize {
		return nil, errGrant
	}
	return data, nil
}

// The embedded receipt keeps existing tool-only records byte-for-byte stable.
type grantFile struct {
	Grant
	Output *grantOutput `json:"output,omitempty"`
}

type grantRecord struct {
	grantFile
	data   []byte
	policy *Policy
}

func readGrant(root *os.Root, id string) (grantRecord, error) {
	var g grantFile
	data, err := grantBytes(root, id)
	if err != nil || json.Unmarshal(data, &g) != nil || g.ID != id {
		return grantRecord{}, errGrant
	}
	// Only accept the writer's exact encoding. This also rejects aliases,
	// duplicate keys, missing fields and unknown settings.
	encoded, err := json.Marshal(g)
	if err != nil || !bytes.Equal(data, encoded) || g.Output != nil && g.Output.ScopeHash != g.scopeHash() {
		return grantRecord{}, errGrant
	}
	p, err := g.compile()
	if err != nil {
		return grantRecord{}, errGrant
	}
	return grantRecord{g, data, p}, nil
}

func saveGrant(root *os.Root, g grantFile) (Grant, error) {
	data, err := json.Marshal(g)
	if err != nil || len(data) > maxGrantSize {
		return Grant{}, errGrantStore
	}
	temp := ".grant-" + rand.Text()
	f, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return Grant{}, errGrantStore
	}
	defer root.Remove(temp)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil || root.Rename(temp, g.ID+".json") != nil {
		return Grant{}, errGrantStore
	}
	return g.Grant, nil
}

func ListGrants() ([]Grant, error) {
	grants := []Grant{}
	root, err := grantRoot(false)
	if errors.Is(err, os.ErrNotExist) {
		return grants, nil
	}
	if err != nil {
		return nil, errGrantStore
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, errGrantStore
	}
	now := time.Now()
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok {
			continue
		}
		g, err := readGrant(root, id)
		if err != nil || g.readRemaining() != nil {
			return nil, errGrantStore
		}
		if g.Status == "active" && !now.Before(g.ExpiresAt) {
			g.Status = "expired"
		}
		grants = append(grants, g.Grant)
	}
	return grants, nil
}
