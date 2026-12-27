package secretref

import (
	"slices"
	"strings"
	"testing"
)

const bitwardenTestID = "a1b2c3d4-5e6f-4789-abcd-0123456789ef"

func TestBitwardenArgs(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	for _, tc := range []struct{ id, session string }{
		{bitwardenTestID, ""},
		{"01234567-89AB-4cDE-8F01-23456789ABCD", "synthetic-session"},
	} {
		t.Setenv("BW_SESSION", tc.session)
		args, err := bitwardenArgs("bw://" + tc.id + "/password")
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"get", "password", tc.id, "--raw", "--nointeraction"}
		if !slices.Equal(args, want) {
			t.Errorf("unexpected bw arguments, want %q", want)
		}
	}
}

func TestBitwardenArgsRejectInvalidReferences(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("BW_SESSION", "synthetic-session")

	const item = "bw://" + bitwardenTestID
	const valid = item + "/password"
	for name, ref := range map[string]string{
		"empty":          "",
		"wrong scheme":   "op://" + bitwardenTestID + "/password",
		"upper scheme":   "BW://" + bitwardenTestID + "/password",
		"missing ID":     "bw:///password",
		"search term":    "bw://acme-prod/password",
		"partial ID":     "bw://a1b2c3d4/password",
		"compact ID":     strings.ReplaceAll(valid, "-", ""),
		"wrong grouping": "bw://a1b2c3d-45e6f-4789-abcd-0123456789ef/password",
		"non-hex ID":     "bw://g1b2c3d4-5e6f-4789-abcd-0123456789ef/password",
		"userinfo":       "bw://user:synthetic-secret@" + bitwardenTestID + "/password",
		"port":           item + ":443/password",
		"option":         "bw://--session=synthetic-session/password",
		"missing field":  item,
		"other field":    item + "/username",
		"upper field":    item + "/Password",
		"escaped field":  item + "/%70assword",
		"extra path":     valid + "/",
		"query":          valid + "?session=synthetic-session",
		"fragment":       valid + "#synthetic-secret",
		"leading space":  " " + valid,
		"newline":        valid + "\n",
		"NUL":            valid + "\x00",
	} {
		t.Run(name, func(t *testing.T) {
			args, err := bitwardenArgs(ref)
			if args != nil || err == nil {
				t.Fatal("invalid reference must return an error and no arguments")
			}
			if err.Error() != "expected bw://<item-uuid>/password" {
				t.Fatal("validation must return a fixed diagnostic without the input")
			}
		})
	}
}

func TestBitwardenProvider(t *testing.T) {
	t.Setenv("BW_SESSION", "synthetic-session")
	checkProvider(t, "bw://a1b2c3d4-5e6f-4789-abcd-0123456789ef/password", "get password a1b2c3d4-5e6f-4789-abcd-0123456789ef --raw --nointeraction")
}
