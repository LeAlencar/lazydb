package cli

import (
	"github.com/lealencar/lazydb/internal/config"
	"github.com/lealencar/lazydb/internal/db"
)

// The connection wizard uses config.Engines for its built-in profile types.
// Optional DuckDB files use --dsn or an environment-backed profile.
type driverCapability struct {
	config.Engine
	Available bool   `json:"available"`
	Setup     string `json:"setup,omitempty"`
}

func driverInfo() []driverCapability {
	drivers := make([]driverCapability, 0, len(config.Engines)+1)
	for _, e := range config.Engines {
		drivers = append(drivers, driverCapability{Engine: e, Available: true})
	}
	duck := driverCapability{Engine: config.Engine{
		ID: "duckdb", Name: "DuckDB", Example: "duckdb:./data.duckdb",
		ReadQuery: "One bounded SELECT, WITH or VALUES on an existing read-only local file, external access disabled",
	}, Available: db.DuckDBAvailable}
	if !duck.Available {
		duck.Setup = db.DuckDBSetup
	}
	return append(drivers, duck)
}
