//go:build cockroachdb

package cli

import (
	"os"
	"testing"
)

func TestCockroachCLI(t *testing.T) {
	const env = "LAZYDB_TEST_COCKROACHDB_DSN"
	if os.Getenv(env) == "" {
		t.Skip("set " + env + " to a disposable loopback CockroachDB")
	}
	isolatedCLI(t)
	run(t, "", 0, "connections", "add", "fixture", "--env", env)
	checkPing(t, "cockroachdb", "--conn", "fixture")
	checkSelect(t, "cockroachdb", "--conn", "fixture")
	if r := runDoctor(t, "", "--ping", "--conn", "fixture"); r.Driver != "cockroachdb" {
		t.Error("doctor did not identify CockroachDB")
	}
}
