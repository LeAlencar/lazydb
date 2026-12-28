package db

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	MaxPageSize  = 200
	PageLifetime = 15 * time.Minute
)

var (
	ErrPageToken = errors.New("invalid or expired page token, restart paging with the original query and connection")
	errPageQuery = errors.New("cannot read query page, check the table, columns and permissions")
)

// QueryPager belongs to one read-only target. Only the offset and original
// deadline enter the encrypted token. The connection and SQL are authenticated
// as additional data, so even the plaintext contains no SQL, DSN or row data.
type QueryPager struct {
	pool   Backend
	aead   cipher.AEAD
	target [sha256.Size]byte
}

// NewQueryPager uses a fresh key for a single MCP session when key is nil.
// The CLI supplies a local key, resolved DSN, profile and SSH settings.
func NewQueryPager(b Backend, key []byte, scope ...string) (*QueryPager, error) {
	if key == nil {
		key = make([]byte, 32)
		rand.Read(key)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	target := []string{"lazydb/query/v1", b.Driver(), b.Host(), b.Database(), b.DefaultSchema()}
	switch pool := b.(type) {
	case *duckdbBackend:
		target = append(target, pool.path)
	case *sqliteBackend:
		// Database() exposes only the basename. Resolve relative paths and links.
		if filepath.IsAbs(pool.path) {
			path, err := filepath.EvalSymlinks(pool.path)
			if err != nil {
				return nil, errPageQuery
			}
			target = append(target, path)
		}
	case interface{ Config() *pgxpool.Config }:
		// A libpq DSN can omit values supplied by the environment.
		c := pool.Config().ConnConfig
		target = append(target, c.User, strconv.Itoa(int(c.Port)))
	}
	data, err := json.Marshal(append(target, scope...))
	if err != nil {
		return nil, errPageQuery
	}
	return &QueryPager{pool: b, aead: aead, target: sha256.Sum256(data)}, nil
}

func (p *QueryPager) position(token string, aad []byte, now time.Time) (offset, expiry int64, err error) {
	if token == "" {
		return 0, now.Add(PageLifetime).Unix(), nil
	}
	encoding := base64.RawURLEncoding.Strict()
	if len(token) != encoding.EncodedLen(16+p.aead.Overhead()) {
		return 0, 0, ErrPageToken
	}
	sealed, err := encoding.DecodeString(token)
	if err != nil {
		return 0, 0, ErrPageToken
	}
	state, err := p.aead.Open(nil, nil, sealed, aad)
	if err != nil || len(state) != 16 {
		return 0, 0, ErrPageToken
	}
	offset = int64(binary.BigEndian.Uint64(state))
	expiry = int64(binary.BigEndian.Uint64(state[8:]))
	if offset <= 0 || offset > math.MaxInt64-MaxPageSize || expiry <= now.Unix() {
		return 0, 0, ErrPageToken
	}
	return offset, expiry, nil
}

// Read returns a continuation only when an extra row exists. Callers can
// change the page size between reads. The deadline never slides forward.
func (p *QueryPager) Read(ctx context.Context, sql string, limit int, token string) (*QueryResult, string, error) {
	if p.pool.Driver() == "clickhouse" {
		return nil, "", ErrClickHousePaging
	}
	if limit < 1 || limit > MaxPageSize {
		return nil, "", errors.New("query page size must be between 1 and 200")
	}
	aad := append(p.target[:], sql...)
	offset, expiry, err := p.position(token, aad, time.Now())
	if err != nil {
		return nil, "", err
	}
	q, err := parsePageSelect(p.pool.Driver(), p.pool.DefaultSchema(), sql)
	if err != nil {
		return nil, "", err
	}
	d, err := browserFor(p.pool)
	reader, ok := p.pool.(queryReader)
	if err != nil || !ok {
		return nil, "", errPageQuery
	}
	cols, err := keyColumns(ctx, d.driver, d.pg, d.pool, q.schema, q.table)
	if err != nil {
		return nil, "", errPageQuery
	}
	stmt, args, err := q.statement(d, cols, offset, limit)
	if err != nil {
		return nil, "", err
	}
	// MySQL's information_schema can omit individual columns for a
	// restricted account. Require a complete projection before relying
	// on the reported key, without fetching any rows.
	if d.driver == "mysql" || d.driver == "mariadb" {
		check := "SELECT * FROM " + d.quote(q.schema) + "." + d.quote(q.table) + " LIMIT 0"
		if _, err := reader.readQuery(ctx, check, readOptions{}); err != nil {
			return nil, "", errPageQuery
		}
	}
	r, err := reader.readQuery(ctx, stmt, readOptions{limit: limit, args: args, orderedPage: true})
	if err != nil {
		return nil, "", errPageQuery
	}
	if !r.Truncated {
		return r, "", nil
	}
	state := binary.BigEndian.AppendUint64(nil, uint64(offset+int64(len(r.Rows))))
	state = binary.BigEndian.AppendUint64(state, uint64(expiry))
	next := p.aead.Seal(nil, nil, state, aad)
	return r, base64.RawURLEncoding.EncodeToString(next), nil
}
