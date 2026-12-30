package analysis

import (
	"context"
	"crypto/cipher"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/privatedb"
	"github.com/lealencar/lazydb/internal/privatefile"
)

const (
	dirName = "analyses"
	schema  = `CREATE TABLE IF NOT EXISTS results (
		id TEXT PRIMARY KEY, expires INTEGER NOT NULL, data BLOB NOT NULL
	)`
	maxSealed = MaxBytes + 4096 // space for timestamps, mask indexes and encryption overhead
)

func open(create, writable bool) (*sql.DB, error) {
	path, err := config.Path()
	if err != nil {
		return nil, errStore
	}
	parent := filepath.Dir(path)
	if create && os.MkdirAll(parent, 0700) != nil {
		return nil, errStore
	}
	info, err := os.Lstat(parent)
	if !create && errors.Is(err, os.ErrNotExist) {
		return nil, errMissing
	}
	if err != nil || !info.IsDir() || !private(info) {
		return nil, errStore
	}
	dir := filepath.Join(parent, dirName)
	file := filepath.Join(dir, "results.db")
	if !writable {
		store, err := privatedb.ReadExisting(file, private)
		if err != nil {
			return nil, errStore
		}
		if store == nil {
			return nil, errMissing
		}
		return store, nil
	}
	if create && os.MkdirAll(dir, 0700) != nil {
		return nil, errStore
	}
	info, err = os.Lstat(dir)
	if !create && errors.Is(err, os.ErrNotExist) {
		return nil, errMissing
	}
	if err != nil || !info.IsDir() || !private(info) {
		return nil, errStore
	}
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		info, err := os.Lstat(file + suffix)
		if errors.Is(err, os.ErrNotExist) {
			if suffix == "" && !create {
				return nil, errMissing
			}
			continue
		}
		if err != nil || !info.Mode().IsRegular() || !private(info) {
			return nil, errStore
		}
	}
	store, err := privatedb.Open(file, schema)
	if err != nil {
		return nil, errStore
	}
	return store, nil
}

func localCipher(create bool) (cipher.AEAD, error) {
	path, err := config.Path()
	if err != nil {
		return nil, errStore
	}
	key := filepath.Join(dirName, "results.key")
	info, err := os.Lstat(filepath.Join(filepath.Dir(path), key))
	if !(create && errors.Is(err, os.ErrNotExist)) && (err != nil || !info.Mode().IsRegular() || !private(info)) {
		return nil, errStore
	}
	return privatefile.Cipher(key, create)
}

const removeExpired = "DELETE FROM results WHERE expires <= ?"

// The first DELETE serializes writers before key creation and the count
// check. Abort the whole transaction on interruption, collision or failure.
func publish(ctx context.Context, id string, r record) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return errStore
	}
	store, err := open(true, true)
	if err != nil {
		return err
	}
	defer store.Close()
	tx, err := store.BeginTx(ctx, nil)
	if err != nil {
		return errStore
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, removeExpired, time.Now().UnixNano()); err != nil {
		return errStore
	}
	var count int
	if tx.QueryRowContext(ctx, "SELECT count(*) FROM results").Scan(&count) != nil {
		return errStore
	}
	if count >= MaxResults {
		return errors.New("private analysis store full, delete a result or wait for expiry")
	}
	// Never replace a missing key for a nonempty store.
	aead, err := localCipher(count == 0)
	if err != nil {
		return errStore
	}
	sealed := aead.Seal(nil, nil, raw, []byte(id))
	if len(sealed) > maxSealed {
		return errStore
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO results(id, expires, data) VALUES (?, ?, ?)", id, r.ExpiresAt.UnixNano(), sealed)
	if err != nil {
		return errStore
	}
	if !time.Now().Before(r.ExpiresAt) {
		return errExpired
	}
	if err := tx.Commit(); err != nil {
		return errStore
	}
	return nil
}

func load(ctx context.Context, id string) (*record, error) {
	store, err := open(false, false)
	if err != nil {
		return nil, err
	}
	defer store.Close()
	var sealed []byte
	var expires int64
	err = store.QueryRowContext(ctx, `SELECT expires,
		CASE WHEN typeof(data)='blob' AND length(data)<=? THEN data END
		FROM results WHERE id=?`, maxSealed, id).Scan(&expires, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errMissing
	}
	if err != nil || len(sealed) == 0 {
		return nil, errRecord
	}
	aead, err := localCipher(false)
	if err != nil {
		return nil, errRecord
	}
	raw, err := aead.Open(nil, nil, sealed, []byte(id))
	var r record
	if err != nil || json.Unmarshal(raw, &r) != nil || len(r.Rows) > MaxBytes ||
		r.ExpiresAt.UnixNano() != expires || r.CapturedAt.IsZero() || !r.ExpiresAt.After(r.CapturedAt) ||
		r.ExpiresAt.Sub(r.CapturedAt) > MaxTTL {
		return nil, errRecord
	}
	if !time.Now().Before(r.ExpiresAt) {
		return nil, errExpired
	}
	return &r, nil
}

// Delete also works for expired or damaged records. No key is needed.
func Delete(ctx context.Context, id string) error {
	if !idPattern.MatchString(id) {
		return errID
	}
	n, err := remove(ctx, "DELETE FROM results WHERE id=?", id)
	if err == nil && n == 0 {
		return errMissing
	}
	return err
}

func Prune(ctx context.Context) (int64, error) {
	n, err := remove(ctx, removeExpired, time.Now().UnixNano())
	if errors.Is(err, errMissing) {
		return 0, nil
	}
	return n, err
}

func remove(ctx context.Context, query string, arg any) (int64, error) {
	store, err := open(false, true)
	if err != nil {
		return 0, err
	}
	defer store.Close()
	result, err := store.ExecContext(ctx, query, arg)
	if err != nil {
		return 0, errStore
	}
	n, err := result.RowsAffected()
	if err != nil {
		return 0, errStore
	}
	return n, nil
}
