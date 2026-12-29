package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
)

// Only encode the entry we own. Never round-trip other settings into a
// replacement file, preview, error or import snippet.
func agentMCPConfig(client string, args []string) string {
	if client == "codex" {
		// JSON string arrays are valid TOML for these printable arguments.
		values, _ := json.Marshal(args)
		return "[mcp_servers.lazydb]\ncommand = \"lazydb\"\nargs = " + string(values) + "\n"
	}
	entry := map[string]any{"type": "stdio", "command": "lazydb", "args": args}
	raw, _ := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{"lazydb": entry}}, "", "  ")
	return string(raw) + "\n"
}

// Return true only for an existing equivalent stdio entry. Extra fields on
// that entry can affect permissions, the environment or the executable.
func agentMCPMatch(client string, raw []byte, args []string) (bool, error) {
	invalid := errors.New("invalid project MCP configuration, check syntax and server entries")
	conflict := errors.New("conflicting lazydb MCP server, review it manually or choose a new project")
	if !utf8.Valid(raw) {
		return false, invalid
	}
	var doc map[string]any
	key := "mcp_servers"
	if client == "codex" {
		if toml.Unmarshal(raw, &doc) != nil {
			return false, invalid
		}
	} else {
		key = "mcpServers"
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		if json.Unmarshal(raw, &doc) != nil || doc == nil || !uniqueAgentJSON(d, 0) {
			return false, invalid
		}
	}
	for name := range doc {
		if name != key && (strings.EqualFold(name, "mcp_servers") || strings.EqualFold(name, "mcpServers")) {
			return false, invalid
		}
	}
	if _, exists := doc[key]; !exists {
		return false, nil
	}
	servers, ok := doc[key].(map[string]any)
	if !ok {
		return false, invalid
	}
	found := false
	for name, server := range servers {
		entry, ok := server.(map[string]any)
		if !ok || strings.TrimSpace(name) == "" {
			return false, invalid
		}
		if !strings.EqualFold(name, "lazydb") {
			continue
		}
		if client == "claude" && entry["type"] == "stdio" {
			delete(entry, "type") // Claude also defaults to stdio when omitted.
		}
		got, err := json.Marshal(entry["args"])
		want, _ := json.Marshal(args)
		if name != "lazydb" || len(entry) != 2 || entry["command"] != "lazydb" || err != nil || !bytes.Equal(got, want) {
			return false, conflict
		}
		found = true
	}
	return found, nil
}

// encoding/json otherwise accepts a second server, command or argument list
// with the same key. Check the original tokens before trusting a match.
func uniqueAgentJSON(d *json.Decoder, depth int) bool {
	if depth > 64 {
		return false
	}
	token, err := d.Token()
	if err != nil {
		return false
	}
	switch token {
	case json.Delim('{'):
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			name, ok := key.(string)
			if err != nil || !ok || seen[name] || !uniqueAgentJSON(d, depth+1) {
				return false
			}
			seen[name] = true
		}
	case json.Delim('['):
		for d.More() {
			if !uniqueAgentJSON(d, depth+1) {
				return false
			}
		}
	default:
		return true
	}
	_, err = d.Token()
	return err == nil
}
