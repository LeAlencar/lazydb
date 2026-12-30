# Shell completion

`lazydb completion bash`, `lazydb completion zsh` and
`lazydb completion fish` print a script to standard output. Generate it
once and refresh it after upgrading lazydb. Generation runs offline.
Pressing **Tab** uses the installed script without launching lazydb or
looking up profiles, environment values, tables or SQL.

## Bash

For this session, run the following command in Bash.

```bash
source <(lazydb completion bash)
```

For future sessions, save the script and add the `source` line to
`~/.bashrc` or another file your interactive shell reads.

```bash
mkdir -p "$HOME/.local/share/lazydb"
lazydb completion bash > "$HOME/.local/share/lazydb/lazydb.bash"
source "$HOME/.local/share/lazydb/lazydb.bash"
```

## Zsh

Save the function under the name `_lazydb`.

```zsh
mkdir -p "$HOME/.zfunc"
lazydb completion zsh > "$HOME/.zfunc/_lazydb"
```

Add the first line below to `~/.zshrc` before your existing `compinit`
call. Include the remaining lines if you are setting up completion for
the first time. Start a new shell to load the function.

```zsh
fpath=("$HOME/.zfunc" $fpath)
autoload -Uz compinit
compinit
```

## Fish

Fish loads the file automatically in new sessions.

```fish
mkdir -p "$__fish_config_dir/completions"
lazydb completion fish > "$__fish_config_dir/completions/lazydb.fish"
```

## Check the installation

Type each prefix and press **Tab** without executing it.

| Prefix | Expected suggestion |
| --- | --- |
| `lazydb help task del` | `delivery` |
| `lazydb --demo que` | `query` |
| `lazydb --conn acme/prod rep` | `report` |
| `lazydb config ch` | `check` |
| `lazydb connections rem` | `remove` |
| `lazydb connections add dev --cl` | `--client` |
| `lazydb query --li` | `--limit` |
| `lazydb query --format c` | `csv` |
| `lazydb completion fi` | `fish` |

The script offers file paths for `--file`, `-f` and `--sqlite`.
Supply client names, connection names, [client aliases](clients.md), URLs and SQL yourself.
Use `lazydb clients --json` to discover configured aliases. Run `lazydb --help`
to check which flags apply to a particular command.
