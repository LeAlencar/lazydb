package reporttemplate

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/plan"
)

var (
	errName      = errors.New("use 1–64 letters (A-Z, a-z), digits, _ or - without a leading -")
	errChanged   = errors.New("report changed or removed. Reopen it or use a new name")
	errDuplicate = errors.New("report already exists. Choose a new name or edit the saved report")
	errWrite     = errors.New("cannot save report. Check permissions and the reports directory")
)

// Draft holds only unbound source. Only opening an existing report grants a
// revision to replace, and changing the name always creates a separate file.
type Draft struct {
	Name, SQL string
	original  string
	info      os.FileInfo
	hash      [sha256.Size]byte
}

func (d Draft) Replacing() bool {
	return d.info != nil && d.Name == d.original
}

// Validate screens the shape offline. Use a neutral value at marker positions
// for the two quoting conventions. Actual reads still use the driver's guards.
func (d Draft) Validate() (*Template, error) {
	if !ValidName(d.Name) {
		return nil, errName
	}
	if len(d.SQL) > MaxBytes {
		return nil, errors.New("report template exceeds 1 MiB")
	}
	t, err := Parse(d.Name, d.SQL)
	if err != nil {
		return nil, err
	}
	query := strings.Join(t.fragments, " NULL ")
	if !plan.IsQuery(query, "sqlite") && !plan.IsQuery(query, "postgres") {
		return nil, errors.New("use one SELECT or VALUES query, optionally with WITH")
	}
	return t, nil
}

// OpenDraft retains the exact bytes, even for a template with broken markers
// that the operator wants to repair.
func OpenDraft(name string) (Draft, error) {
	if !ValidName(name) {
		return Draft{}, errName
	}
	root, err := editRoot(false)
	if err != nil {
		return Draft{}, err
	}
	defer root.Close()
	return readDraft(root, name)
}

func editRoot(create bool) (*os.Root, error) {
	path, err := config.Path()
	if err != nil {
		return nil, errDirectory
	}
	parent := filepath.Dir(path)
	if create && os.MkdirAll(parent, 0700) != nil {
		return nil, errDirectory
	}
	if info, err := os.Lstat(parent); err != nil || !info.IsDir() {
		return nil, errDirectory
	}
	dir := filepath.Join(parent, "reports")
	if create {
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, errDirectory
		}
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return nil, errDirectory
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errDirectory
	}
	if opened, err := root.Stat("."); err != nil || !os.SameFile(info, opened) {
		root.Close()
		return nil, errDirectory
	}
	return root, nil
}

func readDraft(root *os.Root, name string) (Draft, error) {
	f, err := openRegular(root, name+".sql", errChanged, errRead)
	if err != nil {
		return Draft{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Draft{}, errRead
	}
	sql, err := readSource(f)
	if err != nil {
		return Draft{}, err
	}
	return Draft{Name: name, SQL: sql, original: name, info: info, hash: sha256.Sum256([]byte(sql))}, nil
}

// Save publishes complete files only. The exclusive staging name serializes
// writers to this report across processes, including the final version check.
func (d Draft) Save(ctx context.Context) error {
	return d.save(ctx, false, nil)
}

func stageName(name string) string { return ".lazydb-" + name + ".sql.tmp" }

func (d Draft) current(root *os.Root) (Draft, error) {
	current, err := readDraft(root, d.Name)
	if err != nil || !os.SameFile(d.info, current.info) || d.hash != current.hash {
		return Draft{}, errChanged
	}
	// An external editor can replace the name while we read the old file.
	info, err := root.Lstat(d.Name + ".sql")
	if err != nil || !os.SameFile(d.info, info) || !d.info.ModTime().Equal(info.ModTime()) ||
		d.info.Size() != info.Size() || d.info.Mode() != info.Mode() {
		return Draft{}, errChanged
	}
	if info.Mode().Perm()&0200 == 0 {
		return Draft{}, errWrite
	}
	return current, nil
}

func (d Draft) save(ctx context.Context, keep bool, reviewed *History) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := d.Validate(); err != nil {
		return err
	}
	root, err := editRoot(!d.Replacing())
	if err != nil {
		return err
	}
	defer root.Close()
	dst := d.Name + ".sql"
	tmp := stageName(d.Name)
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("cannot stage report. Check for another writer or a leftover temporary file")
	}
	defer func() {
		// After a rename another writer may already own the staging name.
		if tmp != "" {
			root.Remove(tmp)
		}
	}()
	staged, err := f.Stat()
	if err == nil {
		_, err = f.WriteString(d.SQL)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return errWrite
	}
	if info, err := root.Lstat(tmp); err != nil || !os.SameFile(staged, info) || info.Size() != int64(len(d.SQL)) {
		return errWrite
	}
	if d.Replacing() {
		current, err := d.current(root)
		if err != nil {
			return err
		}
		if keep || reviewed != nil {
			if err := saveVersion(ctx, root, current, keep, reviewed); err != nil {
				return err
			}
			if _, err := d.current(root); err != nil {
				return err
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !d.Replacing() {
		if err := root.Link(tmp, dst); errors.Is(err, os.ErrExist) {
			return errDuplicate
		} else if err != nil {
			return errWrite
		}
		return nil
	}
	if err := root.Rename(tmp, dst); err != nil {
		return errWrite
	}
	tmp = ""
	return nil
}
