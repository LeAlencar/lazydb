package reporttemplate

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxVersions = 5
	versionDir  = ".versions"
	// A JSON escape can take six bytes for a single source byte.
	maxVersionBytes = MaxVersions*(6*MaxBytes+256) + 128
)

var (
	errVersions      = errors.New("cannot access private template history")
	errStaleVersions = errors.New("template history changed. Reopen it before continuing")
	// SQL can contain arbitrarily sensitive literals. Block recognizable
	// connection strings and credential assignments even after opt-in.
	credentialText = regexp.MustCompile(`(?i)://|\b(?:sqlite|duckdb):|\b(?:password|pwd|token|api[_-]?key|secret|dsn|lazydb_dsn)['"]?\s*(?:=|:\s*['"]|\s+['"])|\b(?:host|dbname|sslmode)\s*=`)
)

// Version is unbound source only. No run form, preset or profile is serialized.
type Version struct {
	Saved time.Time `json:"saved"`
	SQL   string    `json:"sql"`
}

type versionFile struct {
	Name  string    `json:"name"`
	Items []Version `json:"versions"`
}

// History keeps the exact file reviewed by the operator. Indexes alone can
// silently select another revision after a concurrent replacement.
type History struct {
	file versionFile
	info os.FileInfo
	hash [sha256.Size]byte
}

func (h *History) Len() int                  { return len(h.file.Items) }
func (h *History) Version(index int) Version { return h.file.Items[index] }

func privateVersion(info os.FileInfo) bool {
	return runtime.GOOS == "windows" || info.Mode().Perm()&0077 == 0
}

func versionsRoot(root *os.Root, create bool) (*os.Root, error) {
	if create {
		if err := root.Mkdir(versionDir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, errVersions
		}
	}
	info, err := root.Lstat(versionDir)
	if !create && errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.IsDir() || !privateVersion(info) {
		return nil, errVersions
	}
	dir, err := root.OpenRoot(versionDir)
	if err != nil {
		return nil, errVersions
	}
	if opened, err := dir.Stat("."); err != nil || !os.SameFile(info, opened) || !privateVersion(opened) {
		dir.Close()
		return nil, errVersions
	}
	return dir, nil
}

// ListHistories includes orphaned histories so they can still be deleted.
// Discovery reads no SQL and never creates the private directory.
func ListHistories() ([]string, error) {
	if dir, err := directory(); err != nil || dir == "" {
		return nil, err
	}
	root, err := editRoot(false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dir, err := versionsRoot(root, false)
	if err != nil || dir == nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return nil, errVersions
	}
	var names []string
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".json"); ok && ValidName(name) && e.Type().IsRegular() {
			names = append(names, name)
		}
	}
	return names, nil
}

func OpenHistory(name string) (*History, error) {
	if !ValidName(name) {
		return nil, errName
	}
	root, err := editRoot(false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dir, err := versionsRoot(root, false)
	if err != nil || dir == nil {
		return nil, errVersions
	}
	defer dir.Close()
	h, err := readHistory(dir, name)
	if err != nil || h.info == nil {
		return nil, errVersions
	}
	return h, nil
}

func readHistory(dir *os.Root, name string) (*History, error) {
	f, err := openRegular(dir, name+".json", os.ErrNotExist, errVersions)
	if errors.Is(err, os.ErrNotExist) {
		return &History{file: versionFile{Name: name}}, nil
	}
	if err != nil {
		return nil, errVersions
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !privateVersion(info) || info.Size() > maxVersionBytes {
		return nil, errVersions
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxVersionBytes+1))
	if err != nil || int64(len(raw)) != info.Size() {
		return nil, errVersions
	}
	h := &History{info: info, hash: sha256.Sum256(raw)}
	if json.Unmarshal(raw, &h.file) != nil || h.file.Name != name || h.Len() < 1 || h.Len() > MaxVersions {
		return nil, errVersions
	}
	for _, v := range h.file.Items {
		if v.Saved.IsZero() || len(v.SQL) > MaxBytes || !safeVersion(v.SQL) {
			return nil, errVersions
		}
	}
	if encoded, err := json.Marshal(h.file); err != nil || !bytes.Equal(raw, encoded) {
		return nil, errVersions
	}
	return h, nil
}

func safeVersion(sql string) bool {
	return utf8.ValidString(sql) && !strings.ContainsRune(sql, 0) && !credentialText.MatchString(sql)
}

func (h *History) matches(other *History) bool {
	return other.info != nil && h.info != nil && os.SameFile(h.info, other.info) && h.hash == other.hash
}

// SaveVersion opts into retention for this replacement alone.
func (d Draft) SaveVersion(ctx context.Context) error {
	if !d.Replacing() {
		return errChanged
	}
	return d.save(ctx, true, nil)
}

// Restore replaces only the exact active draft and revision shown together.
func (h *History) Restore(ctx context.Context, current Draft, index int, keep bool) error {
	if !current.Replacing() || current.Name != h.file.Name || index < 0 || index >= h.Len() {
		return errChanged
	}
	current.SQL = h.Version(index).SQL
	return current.save(ctx, keep, h)
}

// Called under the active template's exclusive staging lock. Publish the
// backup before the active file so an archive error cannot lose current SQL.
func saveVersion(ctx context.Context, root *os.Root, current Draft, keep bool, reviewed *History) error {
	if keep && !safeVersion(current.SQL) {
		return errors.New("cannot retain this SQL. Check for credentials or replace with history off")
	}
	dir, err := versionsRoot(root, keep && reviewed == nil)
	if err != nil {
		return err
	}
	if dir == nil {
		return errStaleVersions
	}
	defer dir.Close()
	h, err := readHistory(dir, current.Name)
	if err != nil {
		return err
	}
	if reviewed != nil && !reviewed.matches(h) {
		return errStaleVersions
	}
	if !keep {
		return nil
	}
	h.file.Items = append([]Version{{Saved: time.Now().UTC(), SQL: current.SQL}}, h.file.Items[:min(h.Len(), MaxVersions-1)]...)
	raw, err := json.Marshal(h.file)
	if err != nil || len(raw) > maxVersionBytes {
		return errVersions
	}
	tmp := ".version-" + rand.Text()
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errVersions
	}
	defer dir.Remove(tmp)
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return errVersions
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if dir.Rename(tmp, current.Name+".json") != nil {
		return errVersions
	}
	return nil
}

// Delete discards the reviewed history even if the active template has moved.
func (h *History) Delete(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := editRoot(false)
	if err != nil {
		return err
	}
	defer root.Close()
	name := h.file.Name
	tmp := stageName(name)
	lock, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errStaleVersions
	}
	defer root.Remove(tmp)
	if lock.Close() != nil {
		return errVersions
	}
	dir, err := versionsRoot(root, false)
	if err != nil || dir == nil {
		return errStaleVersions
	}
	defer dir.Close()
	current, err := readHistory(dir, name)
	if err != nil || !h.matches(current) {
		return errStaleVersions
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if dir.Remove(name+".json") != nil {
		return errVersions
	}
	return nil
}
