package cli

import "strings"

const scopedHelpSyntax = "lazydb help COMMAND [SUBCOMMAND] --json"

type commandIndex struct {
	SchemaVersion int            `json:"schema_version"`
	Version       string         `json:"version"`
	ScopedHelp    string         `json:"scoped_help"`
	Commands      []indexCommand `json:"commands"`
}

type indexCommand struct {
	Name        string   `json:"name"`
	ID          string   `json:"id,omitempty"`
	Description string   `json:"description"`
	Aliases     []string `json:"aliases,omitempty"`
}

// Parsing can stop before --brief, including on a malformed boolean value.
// Keep those errors offline and never echo the parser's input.
func isBriefFlag(arg string) bool {
	return arg == "--brief" || strings.HasPrefix(arg, "--brief=")
}

func (cmd command) indexEntry() indexCommand {
	entry := indexCommand{Name: cmd.Name, ID: cmd.formID(), Description: cmd.Description}
	if cmd.Name == "connections" {
		entry.Aliases = []string{"connections list"}
	}
	return entry
}

// Preserve registry order and the full path without building any schemas.
func briefGuide(version string) commandIndex {
	index := commandIndex{
		SchemaVersion: 1,
		Version:       version,
		ScopedHelp:    scopedHelpSyntax,
		Commands:      make([]indexCommand, 0, len(commands)),
	}
	for _, cmd := range commands {
		index.Commands = append(index.Commands, cmd.indexEntry())
	}
	return index
}
