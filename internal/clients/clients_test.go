package clients

import (
	"testing"

	"github.com/lealencar/lazydb/internal/config"
)

func TestStaleAndAmbiguousClientReferences(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"HOME", "APPDATA", "USERPROFILE", "XDG_CONFIG_HOME"} {
		t.Setenv(key, dir)
	}
	cfg := &config.Config{
		Connections: []config.Connection{
			{Name: "alias", Env: "FIRST"}, {Name: "alias", Env: "SECOND", Production: true},
			{Name: "broken"}, {Name: "safe", Env: "UNSET_URL"},
		},
		Clients: []config.Client{
			{Name: "Alpha", Profiles: []string{"gone", "alias", "broken"}, Queries: []config.ClientResource{{Name: "deleted"}}, Reports: []config.ClientResource{{Name: "old"}}},
			{Name: "Beta", Profiles: []string{"safe"}},
		},
	}
	cfg.Clients[0].Aliases = config.ClientAliases{"deleted": "gone", "duplicate": "alias", "bad": "broken"}
	groups, err := List(cfg, "")
	if err != nil || len(groups) != 2 {
		t.Fatal(groups, err)
	}
	a := groups[0]
	for _, profile := range a.Profiles {
		if len(profile.Aliases) > 0 {
			t.Fatal("advertised an unusable alias", profile)
		}
	}
	for alias := range cfg.Clients[0].Aliases {
		if _, err := cfg.ResolveConnection("Alpha/" + alias); err == nil {
			t.Fatal("resolved an unavailable profile", alias)
		}
	}
	if a.Profiles[0].Status != "missing" || a.Profiles[1].Status != "ambiguous" || !a.Profiles[1].Production ||
		a.Profiles[2].Status != "invalid" || a.Queries[0].Status != "missing" || a.Reports[0].Status != "missing" ||
		groups[1].Profiles[0].Status != "ok" || Check(cfg) == nil {
		t.Fatal("guessed a target or hid unavailable references", groups)
	}
	cfg.Clients[0].Reports[0].Name = "../bad"
	if _, err := List(cfg, "Alpha"); err == nil {
		t.Fatal("accepted a path instead of a template name")
	}
	if got, err := List(cfg, "Beta"); err != nil || len(got) != 1 || got[0].Name != "Beta" {
		t.Fatal("unrelated stale resources blocked Beta", got, err)
	}
}
