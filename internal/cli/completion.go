package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lealencar/lazydb/internal/mcpserver"
	"github.com/spf13/pflag"
)

// Generate static candidates from the same registries as --help. No completion
// needs to invoke lazydb, resolve a profile or inspect a database.
func completion(shell string) (string, error) {
	var names, flags, values []string
	subs := make(map[string][]string)
	for _, cmd := range commands {
		name, sub, _ := strings.Cut(cmd.Name, " ")
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
		switch {
		case sub != "":
			subs[name] = append(subs[name], sub)
		case name == "connections":
			subs[name] = append(subs[name], "list")
		case name == "completion":
			subs[name] = strings.Split(cmd.Args, "|")
		}
	}
	subs["help"] = append(slices.Clone(names), "task")
	for _, task := range helpTasks {
		subs["help_task"] = append(subs["help_task"], task.Key)
	}
	names = append(names, "help")

	// Task keys such as render can otherwise enable unrelated flag completions.
	const fishFlag = "complete -c lazydb -n 'not __lazydb_task_help' -l "
	var fishFlags strings.Builder
	new(options).flags().VisitAll(func(f *pflag.Flag) {
		if f.Hidden {
			return
		}
		opts := []string{"--" + f.Name}
		fishFlags.WriteString(fishFlag + f.Name)
		if f.Shorthand != "" {
			opts = append(opts, "-"+f.Shorthand)
			fmt.Fprintf(&fishFlags, " -s %s", f.Shorthand)
		}
		flags = append(flags, opts...)
		if f.NoOptDefVal == "" {
			values = append(values, opts...)
			switch f.Name {
			case "file", "policy", "discovery", "sqlite", "pdf", "html", "csv", "xlsx", "parquet", "report-theme", "annotations", "snapshot", "since", "retry-failed", "contract", "receipt", "include", "zip", "manifest":
				fishFlags.WriteString(" -r -F")
			case "source":
				fishFlags.WriteString(" -x -a 'cli tui mcp'")
			case "verification":
				fishFlags.WriteString(" -x -a 'verified unchecked'")
			case "reviewed-status":
				fishFlags.WriteString(" -x -a 'incomplete unknown'")
			case "op-driver":
				fmt.Fprintf(&fishFlags, " -x -a '%s'", strings.Join(opDrivers, " "))
			case "chart":
				fishFlags.WriteString(" -x -a 'line bar auto'")
			case "client":
				fishFlags.WriteString(" -n '__lazydb_commands agent' -x -a 'codex claude'\n" + fishFlag + "client -n 'not __lazydb_commands agent' -x")
			case "input":
				fishFlags.WriteString(" -x -a 'json jsonl csv'\n" + fishFlag + "input -n '__fish_seen_subcommand_from render' -x -a 'parquet'")
			case "metrics":
				fmt.Fprintf(&fishFlags, " -x -a '%s'", strings.Join(statsMetrics, " "))
			case "tool":
				fmt.Fprintf(&fishFlags, " -n '__lazydb_commands agent' -x -a '%s'\n", strings.Join(mcpserver.GrantTools(), " "))
				fmt.Fprintf(&fishFlags, "complete -c lazydb -l tool -n 'not __lazydb_commands agent' -x -a '%s'", strings.Join(grantToolNames(), " "))
			case "format":
				fishFlags.WriteString(" -n 'not __lazydb_commands capabilities; and not __lazydb_commands open' -x -a 'table json csv'\n" + fishFlag + "format -n '__lazydb_commands capabilities; or __lazydb_commands open' -x -a json\n" + fishFlag + "format -n 'contains -- context (commandline -opc)' -x -a markdown")
			case "output-dir", "require-approval", "approvals":
				fishFlags.WriteString(" -x -a '(__fish_complete_directories)'")
			case "output-format":
				fmt.Fprintf(&fishFlags, " -n '__lazydb_commands grants' -x -a '%s'\n", strings.Join(mcpserver.ReportFormats(), " "))
				fmt.Fprintf(&fishFlags, fishFlag+"output-format -n '__lazydb_commands receipts' -x -a '%s'\n", strings.Join(historyFormats, " "))
				fmt.Fprintf(&fishFlags, fishFlag+"output-format -n 'not __lazydb_commands grants; and not __lazydb_commands receipts' -x -a '%s'", strings.Join(reportFormats, " "))
			case "ssh-known-hosts":
				fishFlags.WriteString(" -r -F -d 'OpenSSH known_hosts file'")
			default:
				fishFlags.WriteString(" -x")
			}
		}
		fishFlags.WriteByte('\n')
	})

	var cases strings.Builder
	for _, name := range append(names, "help_task") {
		if choices := subs[name]; len(choices) != 0 {
			if shell == "fish" {
				fmt.Fprintf(&cases, "        case %s\n            printf '%%s\\n' %s\n", name, strings.Join(choices, " "))
			} else {
				fmt.Fprintf(&cases, "            %s) candidates=(%s) ;;\n", name, strings.Join(choices, " "))
			}
		}
	}

	switch shell {
	case "fish":
		return fmt.Sprintf(fishCompletion, strings.Join(values, " "), strings.Join(names, " "), cases.String(), fishFlags.String()), nil
	case "bash", "zsh":
		start, end := bashStart, bashEnd
		files, dirs := fmt.Sprintf(bashFiles, "-f"), fmt.Sprintf(bashFiles, "-d")
		if shell == "zsh" {
			start, files, dirs, end = zshStart, "_files", "_files -/", zshEnd
		}
		return start + fmt.Sprintf(completionBody, strings.Join(values, "|"), strings.Join(opDrivers, " "), strings.Join(statsMetrics, " "),
			strings.Join(mcpserver.GrantTools(), " "), strings.Join(grantToolNames(), " "), strings.Join(mcpserver.ReportFormats(), " "), strings.Join(reportFormats, " "), dirs, files,
			strings.Join(flags, " "), strings.Join(names, " "), cases.String()) + end, nil
	default:
		return "", errors.New("usage: lazydb completion bash|zsh|fish")
	}
}

const bashStart = `_lazydb() {
    local cur="${COMP_WORDS[COMP_CWORD]}"
    COMPREPLY=()
    set -- "${COMP_WORDS[@]:1:COMP_CWORD-1}"
`
const bashFiles = `if type compopt >/dev/null 2>&1; then compopt -o filenames 2>/dev/null || :; fi
        while IFS= read -r word; do COMPREPLY+=("$word"); done < <(compgen %s -- "$cur")`
const bashEnd = `    for word in "${candidates[@]}"; do
        if [[ $word == "$cur"* ]]; then COMPREPLY+=("$word"); fi
    done
}
complete -F _lazydb lazydb
`

// Zsh loads this file as the body of the _lazydb completion function.
const zshStart = `#compdef lazydb
    local cur="$PREFIX"
    set -- "${(@)words[2,CURRENT-1]}"
`
const zshEnd = `    compadd -- "${candidates[@]}"
`

// Both shells expose the words before the cursor as positional parameters.
// Skip flag values even when they happen to look like commands.
const completionBody = `    local word cmd='' pending='' first=''
    local -a candidates
    for word in "$@"; do
        if [[ -n $pending ]]; then
            if [[ $word != '=' ]]; then pending=''; fi
            continue
        fi
        case "$word" in
            --) return 0 ;;
            --ssh-known-hosts|--policy|--discovery|--report-theme|--annotations|--snapshot|--since|--retry-failed|--contract|--receipt|--include|--zip|--manifest) pending=--file ;;
            %s) pending=$word ;;
            -*) ;;
            *) if [[ -z $cmd ]]; then cmd=$word; first=$word
               elif [[ $cmd == help && $word == task ]]; then cmd=help_task; first=help_task
               elif [[ $cmd == report && $word == verify ]]; then cmd=verify
               elif [[ $cmd != context ]]; then cmd=done; fi ;;
        esac
    done
    if [[ $pending == --input ]]; then
        candidates=(json jsonl csv)
        if [[ $cmd == render || -z $cmd ]]; then candidates+=(parquet); fi
    elif [[ $pending == --chart ]]; then
        candidates=(line bar auto)
    elif [[ $pending == --client && $first == agent ]]; then
        candidates=(codex claude)
    elif [[ $pending == --source ]]; then
        candidates=(cli tui mcp)
    elif [[ $pending == --verification ]]; then
        candidates=(verified unchecked)
    elif [[ $pending == --reviewed-status ]]; then
        candidates=(incomplete unknown)
    elif [[ $pending == --op-driver ]]; then
        candidates=(%s)
    elif [[ $pending == --metrics ]]; then
        candidates=(%s)
    elif [[ $pending == --tool ]]; then
        if [[ $first == agent ]]; then candidates=(%s); else candidates=(%s); fi
    elif [[ $pending == --format ]]; then
        candidates=(table json)
        if [[ $cmd == capabilities || $first == open || $first == help_task ]]; then candidates=(json); fi
        if [[ $cmd == query || -z $cmd ]]; then candidates+=(csv); fi
        if [[ $cmd == context || -z $cmd ]]; then candidates+=(markdown); fi
    elif [[ $pending == --output-format ]]; then
        if [[ $first == grants ]]; then candidates=(%s); else candidates=(%s); fi
        if [[ $first == receipts ]]; then candidates+=(markdown json zip); fi
    elif [[ $pending == --output-dir || $pending == --require-approval || $pending == --approvals || ( -z $pending && $cmd == approvals && $cur != -* ) ]]; then
        %s
        return 0
    elif [[ $pending == --file || $pending == -f || $pending == --sqlite || $pending == --pdf || $pending == --html || $pending == --csv || $pending == --xlsx || $pending == --parquet || ( -z $pending && $cmd == verify && $cur != -* ) ]]; then
        %s
        return 0
    elif [[ -n $pending ]]; then
        return 0
    elif [[ $cur == -* ]]; then
        candidates=(%s)
        if [[ $cmd == help ]]; then candidates+=(--brief); fi
        if [[ $first == help_task ]]; then candidates=(--json --format --limit); fi
    else
        case "$cmd" in
            '') candidates=(%s) ;;
%s            *) return 0 ;;
        esac
    fi
`

const fishCompletion = `function __lazydb_commands
    set -l words (commandline -opc)
    set -e words[1]
    set -l cmd ''
    set -l pending 0
    for word in $words
        if test $pending = 1
            set pending 0
            continue
        end
        switch "$word"
            case '--'
                return
            case %s
                set pending 1
            case '-*'
                continue
            case '*'
                if test (count $argv) -eq 1
                    test "$word" = "$argv[1]"
                    return $status
                end
                if test "$cmd" = help; and test "$word" = task
                    set cmd help_task
                    continue
                end
                test -z "$cmd"; or return
                set cmd "$word"
        end
    end
    test $pending = 0; or return
    if test "$argv[1]" = --exact
        test "$cmd" = "$argv[2]"
        return $status
    end
    test (count $argv) -eq 0; or return 1
    switch "$cmd"
        case ''
            printf '%%s\n' %s
%s    end
end
function __lazydb_task_help
    __lazydb_commands help; and __fish_seen_subcommand_from task
end
complete -c lazydb -f -a '(__lazydb_commands)'
complete -c lazydb -n '__lazydb_task_help' -l json
complete -c lazydb -n '__lazydb_task_help' -l format -x -a json
complete -c lazydb -n '__lazydb_task_help' -l limit -x
complete -c lazydb -n '__lazydb_commands report; and __fish_seen_subcommand_from verify' -F
complete -c lazydb -n '__lazydb_commands --exact help' -l brief
complete -c lazydb -n '__fish_seen_subcommand_from approvals' -a '(__fish_complete_directories)'
%s`
