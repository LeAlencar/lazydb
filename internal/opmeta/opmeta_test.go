package opmeta

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestChoices(t *testing.T) {
	for _, tc := range []struct {
		vault, item, data string
		want              error
	}{
		{"", "", "null", ErrInvalid},
		{"", "", `[{"id":"x"}] do_not_emit`, ErrInvalid},
		{"", "", `[{"name":"no ID"}]`, ErrInvalid},
		{"", "", `[{"id":"--reveal"}]`, ErrInvalid},
		{"", "", `[{"id":"a/b"}]`, ErrInvalid},
		{"", "", `[{"id":"a"},{"id":"A"}]`, ErrAmbiguous},
		{"", "", `[{"id":"a","name":"B"},{"id":"b"}]`, ErrAmbiguous},
		{"v", "", `[{"id":"a","vault":{"id":"another"}}]`, ErrInvalid},
		{"v", "i", `{"id":"wrong","vault":{"id":"v"},"fields":[]}`, ErrInvalid},
		{"v", "i", `{"id":"i","vault":{"id":"wrong"},"fields":[]}`, ErrInvalid},
		{"v", "i", `{"id":"i","vault":{"id":"v"},"fields":[{"id":"u","label":"pass"},{"id":"pass"}]}`, ErrAmbiguous},
		{"", "", "[" + strings.Repeat(`{"id":"a"},`, MaxChoices) + `{"id":"b"}]`, ErrTooLarge},
	} {
		if got, err := choices([]byte(tc.data), tc.vault, tc.item); got != nil || err != tc.want {
			t.Errorf("expected %v, got %v", tc.want, err)
		}
	}

	raw := `[{"id":"a","name":"do_not_emit\u001b]52;c;data\u0007"},
	         {"id":"b","name":"do_not_emit\nnext"},
	         {"id":"c","name":"\u202edo_not_emit"},
	         {"id":"d","name":"postgres://do_not_emit@host/db"},
	         {"id":"e","name":"password=do_not_emit"},
	         {"id":"f","name":"` + strings.Repeat("a", 257) + `"}]`
	got, err := choices([]byte(raw), "", "")
	if err != nil || len(got) != 6 {
		t.Fatal("missing safe alternatives")
	}
	for _, choice := range got {
		if choice.Label != choice.ID {
			t.Error("unsafe label survived projection")
		}
	}
}

func TestMetadataCLI(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, ids := range [][2]string{{"", "i"}, {"--bad", ""}, {"v", "-"}, {"v", "bad/id"}} {
		if _, err := List(t.Context(), ids[0], ids[1]); err != ErrInvalid {
			t.Error("invalid IDs reached the command")
		}
	}
	if _, err := List(t.Context(), "", ""); err != ErrMissing {
		t.Fatal("expected missing CLI")
	}
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake executable")
	}
	dir, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("LAZYDB_FAKE_LOG", filepath.Join(t.TempDir(), "calls"))
	for _, key := range []string{"OP_CACHE", "OP_DEBUG", "OP_BIOMETRIC_UNLOCK_ENABLED"} {
		t.Setenv(key, "true")
	}
	t.Setenv("LAZYDB_FAKE_MODE", "")
	got, err := List(t.Context(), "v2", "i2")
	if err != nil || !slices.Equal(got, []Choice{{"username", "User"}, {"f2", "database_url"}}) {
		t.Fatal("unexpected field metadata")
	}
	for mode, want := range map[string]error{"locked": ErrAccess, "flood": ErrTooLarge, "broken": ErrInvalid, "ambiguous": ErrAmbiguous} {
		t.Setenv("LAZYDB_FAKE_MODE", mode)
		if got, err := List(t.Context(), "", ""); got != nil || err != want {
			t.Errorf("%s: expected %v, got %v", mode, want, err)
		}
	}
	t.Setenv("LAZYDB_FAKE_MODE", "slow")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := List(ctx, "", ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("lookup did not honor deadline")
	}
}
