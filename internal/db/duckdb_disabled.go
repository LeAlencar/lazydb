//go:build !duckdb || !cgo || !(((linux || darwin) && (amd64 || arm64)) || (windows && amd64))

package db

import (
	"context"

	"github.com/lealencar/lazydb/internal/errcode"
)

const DuckDBAvailable = false

func openDuckDB(context.Context, string) (Backend, error) {
	return nil, errcode.InvalidProfile.New(DuckDBSetup)
}
