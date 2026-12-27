package queryeditor

import "testing"

func TestChangesCatalog(t *testing.T) {
	for _, tc := range []struct {
		driver string
		sql    string
		want   bool
	}{
		{"sqlite", "/* migration */ aLtEr TABLE t ADD COLUMN id INTEGER", true},
		{"sqlite", "ATTACH DATABASE ':memory:' AS extra", true},
		{"postgres", "SELECT 1; -- role\n SET ROLE reader", true},
		{"postgres", "REVOKE ALL ON t FROM reader", true},
		{"postgres", "SELECT $$ ALTER TABLE $$ AS label", false},
		{"sqlserver", "SELECT * INTO target FROM source", true},
		{"sqlserver", "SELECT [drop] FROM t -- CREATE", false},
		{"mysql", "UPDATE t SET x = 'drop'", false},
		{"mysql", "SELECT 1 /* drop */", false},
	} {
		if got := ChangesCatalog(tc.sql, tc.driver); got != tc.want {
			t.Errorf("%s %q: got %v, want %v", tc.driver, tc.sql, got, tc.want)
		}
	}
}
