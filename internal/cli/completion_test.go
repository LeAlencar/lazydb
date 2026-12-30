package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/pflag"
)

func TestCompletionRegistry(t *testing.T) {
	t.Setenv("LAZYDB_DSN", "offline-only-secret")
	for _, shell := range []string{"bash", "zsh", "fish"} {
		script, err := completion(shell)
		if err != nil || strings.Contains(script, "offline-only-secret") || strings.Contains(script, "%!") {
			t.Fatalf("%s: invalid completion script, %v", shell, err)
		}
		again, err := completion(shell)
		if err != nil || script != again {
			t.Errorf("%s: unstable output", shell)
		}
		for _, cmd := range commands {
			for _, word := range strings.Fields(cmd.Name) {
				if !strings.Contains(script, word) {
					t.Errorf("%s: missing command %s", shell, cmd.Name)
				}
			}
		}
		new(options).flags().VisitAll(func(f *pflag.Flag) {
			long, short := "--", "-"
			if shell == "fish" {
				long, short = "-l ", "-s "
			}
			if !f.Hidden && (!strings.Contains(script, long+f.Name) || f.Shorthand != "" && !strings.Contains(script, short+f.Shorthand)) {
				t.Errorf("%s: missing flag %s", shell, f.Name)
			}
		})
	}
	if script, err := completion("unknown"); script != "" || err == nil {
		t.Fatal("accepted unsupported shell")
	}
}

func TestCompletionShells(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			bin, err := exec.LookPath(shell)
			if err != nil {
				t.Logf("%s is unavailable, checked the generated script only", shell)
				return
			}
			script, err := completion(shell)
			if err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			if err := os.WriteFile(filepath.Join(home, "known_hosts"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(home, "exports"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(home, "theme.json"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", home)
			t.Setenv("XDG_DATA_HOME", home)
			t.Setenv("BASH_ENV", "")
			t.Setenv("ZDOTDIR", home)
			var args []string
			switch shell {
			case "bash":
				args = []string{"--noprofile", "--norc", "-c", script + `
COMP_WORDS=("$@")
COMP_CWORD=$(($#-1))
_lazydb
printf '%s\n' "${COMPREPLY[@]}"
`, "bash"}
			case "zsh":
				// Mimic autoload and capture the candidates sent to the line editor.
				args = []string{"-f", "-c", `compadd() {
    shift
    local item
    for item in "$@"; do
        if [[ $item == "$PREFIX"* ]]; then print -r -- "$item"; fi
    done
}
_files() { print -rl -- "$PREFIX"*(N); }
_lazydb() {
` + script + `
}
words=("$@")
CURRENT=$#
PREFIX=$words[CURRENT]
_lazydb
`, "zsh"}
			case "fish":
				args = []string{"--no-config", "-c", script + `complete -C "$argv[1]"`}
			}
			for _, tc := range []struct{ line, want string }{
				{"lazydb he", "help"},
				{"lazydb help --br", "--brief"},
				{"lazydb help --format t", "table"},
				{"lazydb help ta", "task"},
				{"lazydb help task di", "discovery"},
				{"lazydb help --json task de", "delivery"},
				{"lazydb help task delivery --li", "--limit"},
				{"lazydb help task verify --format j", "json"},
				{"lazydb help task verify --format t", ""},
				{"lazydb help task --brie", ""},
				{"lazydb help task --tas", ""},
				{"lazydb help task render ", ""},
				{"lazydb grants create --task di", ""},
				{"lazydb help qu", "query"},
				{"lazydb analysis sa", "save"},
				{"lazydb analysis ins", "inspect"},
				{"lazydb analysis re", "read"},
				{"lazydb analysis de", "delete"},
				{"lazydb analysis pr", "prune"},
				{"lazydb help op", "open"},
				{"lazydb open ID --format j", "json"},
				{"lazydb open ID --format t", ""},
				{"lazydb cap", "capabilities"},
				{"lazydb help cap", "capabilities"},
				{"lazydb capabilities --format j", "json"},
				{"lazydb capabilities --format t", ""},
				{"lazydb capabilities --policy the", "theme.json"},
				{"lazydb help query --brie", ""},
				{"lazydb query --brie", ""},
				{"lazydb query --bu", "--budget"},
				{"lazydb --demo qu", "query"},
				{"lazydb --demo exp", "explain"},
				{"lazydb --conn config con", "context"},
				{"lazydb context --bu", "--budget"},
				{"lazydb context --gl", "--glossary"},
				{"lazydb context --annotations the", "theme.json"},
				{"lazydb context --since the", "theme.json"},
				{"lazydb context --snapshot the", "theme.json"},
				{"lazydb context --table orders --budget 1200 --format mar", "markdown"},
				{"lazydb --conn acme/prod rep", "report"},
				{"lazydb --conn acme/prod report pre", "preview"},
				{"lazydb --conn acme/prod report comp", "compare"},
				{"lazydb report compare sales --per", "--period"},
				{"lazydb --conn acme/", ""},
				{"lazydb cli", "clients"},
				{"lazydb --timeout 2s jo", "join"},
				{"lazydb config ", "check"},
				{"lazydb grants r", "revoke"},
				{"lazydb grants create --tool des", "describe"},
				{"lazydb grants create --tool prop", "propose_export"},
				{"lazydb grants create --tool propose_export --allow", "--allow-sql"},
				{"lazydb grants create --rep", "--report"},
				{"lazydb grants create --report ", ""},
				{"lazydb grants create --report orders --output-format h", "html"},
				{"lazydb grants create --report orders --output-format p", ""},
				{"lazydb grants create --report orders --output-dir exp", "exports"},
				{"lazydb --conn grants report run sales --output-format p", "pdf"},
				{"lazydb mcp --gr", "--grant"},
				{"lazydb mcp rec", "receipt"},
				{"lazydb mcp res", "restrict"},
				{"lazydb mcp restrict North --output-dir exp", "exports"},
				{"lazydb mcp restrict North --review-id ", ""},
				{"lazydb mcp --grant ", ""},
				{"lazydb agent i", "init"},
				{"lazydb agent s", "session"},
				{"lazydb agent session --tool de", "describe"},
				{"lazydb agent session --tool prop", ""},
				{"lazydb agent session --total-ca", "--total-calls"},
				{"lazydb agent init --client co", "codex"},
				{"lazydb agent init --client cl", "claude"},
				{"lazydb agent init --client codex --output-dir exp", "exports"},
				{"lazydb clients a", "add"},
				{"lazydb clients add acme --pro", "--profile"},
				{"lazydb clients add acme --profile ", ""},
				{"lazydb connections ", "list"},
				{"lazydb connections im", "import"},
				{"lazydb connections import --ap", "--apply"},
				{"lazydb connections op-l", "op-list"},
				{"lazydb connections import-o", "import-op"},
				{"lazydb connections import-op --rev", "--review-id"},
				{"lazydb connections import-op --review-id ", ""},
				{"lazydb connections r", "remove"},
				{"lazydb connections add demo --cl", "--client"},
				{"lazydb connections add demo --client ", ""},
				{"lazydb connections add demo --client acme --en", "--env"},
				{"lazydb connections add demo --op-driver ora", "oracle"},
				{"lazydb connections add demo --op-driver cock", "cockroachdb"},
				{"lazydb connections add demo --ssh-known-hosts kno", "known_hosts"},
				{"lazydb render --report-theme the", "theme.json"},
				{"lazydb report --contract the", "theme.json"},
				{"lazydb batch rep", "report"},
				{"lazydb batch ch", "check"},
				{"lazydb batch del", "deliver"},
				{"lazydb batch deliver sales --output-format h", "html"},
				{"lazydb batch report --target ", ""},
				{"lazydb batch report --retry-failed the", "theme.json"},
				{"lazydb completion ", "fish"},
				{"lazydb --demo report pre", "preview"},
				{"lazydb report ver", "verify"},
				{"lazydb report verify the", "theme.json"},
				{"lazydb report --manifest the", "theme.json"},
				{"lazydb report bu", "bundle"},
				{"lazydb report del", "deliver"},
				{"lazydb report pac", "package"},
				{"lazydb report package -f the", "theme.json"},
				{"lazydb report deliver sales --output-format h", "html"},
				{"lazydb report deliver sales --rev", "--review"},
				{"lazydb report bundle --reviewed-status u", "unknown"},
				{"lazydb report bundle --include the", "theme.json"},
				{"lazydb report bundle --receipt the", "theme.json"},
				{"lazydb report bundle --zip the", "theme.json"},
				{"lazydb receipts pa", "paths"},
				{"lazydb --conn reader receipts tr", "trend"},
				{"lazydb receipts trend orders --warn-p", "--warn-percent"},
				{"lazydb report run orders --deliv", "--delivery-id"},
				{"lazydb receipts list --output-format p", "pdf"},
				{"lazydb receipts list --output-format z", "zip"},
				{"lazydb receipts list --source m", "mcp"},
				{"lazydb receipts list --verification u", "unchecked"},
				{"lazydb --demo report --keep", "--keep-receipts"},
				{"lazydb query --li", "--limit"},
				{"lazydb dash", "dashboard"},
				{"lazydb query --format ", "csv"},
				{"lazydb report run orders --output-dir exp", "exports"},
				{"lazydb report run orders --output-format x", "xlsx"},
				{"lazydb render --chart ", "line"},
				{"lazydb diff q", "query"},
				{"lazydb render --paged --input pa", "parquet"},
				{"lazydb stats --input ", "jsonl"},
				{"lazydb stats ", "query"},
				{"lazydb stats --metrics ", "distribution"},
				{"lazydb --dsn ", ""},
				{"lazydb connections remove ", ""},
			} {
				words := strings.Split(tc.line, " ")
				if shell == "fish" {
					words = []string{tc.line}
				}
				cmd := exec.Command(bin, append(args, words...)...)
				cmd.Dir = home
				out, err := cmd.CombinedOutput()
				matches := strings.Fields(string(out))
				found := slices.Contains(matches, tc.want) || slices.Contains(matches, tc.want+"/")
				if tc.line == "lazydb stats --input " && slices.Contains(matches, "parquet") {
					t.Fatal("Parquet requires paged render")
				}
				if tc.want == "" {
					found = len(matches) == 0
				}
				if err != nil || !found {
					t.Errorf("%q: wanted %q, got %q, %v", tc.line, tc.want, out, err)
				}
			}
		})
	}
}
