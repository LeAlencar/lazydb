//go:build !duckdb || !cgo || !(((linux || darwin) && (amd64 || arm64)) || (windows && amd64))

package errcode

func duckDBCategory(error) string { return "" }
