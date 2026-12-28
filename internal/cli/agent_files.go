package cli

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/lealencar/lazydb/skills"
)

func (p *agentPlan) prepare(ctx context.Context, args []string) error {
	invalid := errors.New("choose a project directory other than your home, a filesystem root or a symlink")
	info, err := os.Lstat(p.Directory)
	if err != nil || !info.IsDir() || filepath.Dir(p.Directory) == p.Directory {
		return invalid
	}
	// The project layout also names personal settings when rooted at HOME.
	if home, err := os.UserHomeDir(); err == nil {
		if h, err := os.Stat(home); err == nil && os.SameFile(info, h) {
			return invalid
		}
	}
	root, err := os.OpenRoot(p.Directory)
	if err != nil {
		return invalid
	}
	defer root.Close()
	if opened, err := root.Stat("."); err != nil || !os.SameFile(info, opened) {
		return invalid
	}

	skill, config, snippet := ".agents/skills/lazydb/SKILL.md", ".codex/config.toml", "lazydb-mcp.toml"
	entry := "[mcp_servers.lazydb]"
	if p.Client == "claude" {
		skill, config, snippet = ".claude/skills/lazydb/SKILL.md", ".mcp.json", "lazydb-mcp.json"
		entry = "mcpServers.lazydb"
	}
	p.MCPConfig = agentMCPConfig(p.Client, args)
	p.Remove = fmt.Sprintf("To remove, delete only the %s entry you added in %s and your unchanged copy of %s.", entry, config, skill)

	// Finish every conflict check before creating even a parent directory.
	p.Files = []agentFile{{skill, "create"}, {config, "create"}}
	for i := 0; i < len(p.Files); i++ {
		file := &p.Files[i]
		data, exists, err := readAgentFile(root, file.Path)
		if err != nil {
			return fmt.Errorf("check %s and its parents, expected regular files up to 1 MiB and no symlinks", file.Path)
		}
		if !exists {
			continue
		}
		file.Action = "unchanged"
		switch file.Path {
		case config:
			matches, err := agentMCPMatch(p.Client, data, args)
			if err != nil {
				return err
			}
			if !matches {
				file.Action = "manual_import"
				p.Import = fmt.Sprintf("Keep %s. Manually merge just %s from %s, then repeat the preview to verify.", config, entry, snippet)
				p.Remove += " Delete your unchanged " + snippet + " after import."
				p.Files = append(p.Files, agentFile{snippet, "create"})
			}
		case skill:
			if string(data) != skills.LazyDB {
				return fmt.Errorf("conflicting %s, review the existing skill or choose a new project", skill)
			}
		default:
			if string(data) != p.MCPConfig {
				return fmt.Errorf("conflicting %s, choose a new project", snippet)
			}
		}
	}
	if !p.Applied || ctx.Err() != nil {
		return ctx.Err()
	}
	return p.publish(ctx, root, skill)
}

// All names are fixed project-relative paths. Reject links even if they
// point back inside the project. os.Root also confines concurrent changes.
func readAgentFile(root *os.Root, path string) ([]byte, bool, error) {
	for dir := filepath.Dir(path); dir != "."; dir = filepath.Dir(dir) {
		info, err := root.Lstat(dir)
		if !errors.Is(err, os.ErrNotExist) && (err != nil || !info.IsDir()) {
			return nil, false, errors.New("invalid directory")
		}
	}
	const limit = 1 << 20
	info, err := root.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, false, errors.New("invalid file")
	}
	f, err := root.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(opened, info) {
		return nil, false, errors.New("file changed")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) != info.Size() {
		return nil, false, errors.New("cannot read file")
	}
	return data, true, nil
}

func (p agentPlan) publish(ctx context.Context, root *os.Root, skill string) (err error) {
	created := map[string]os.FileInfo{}
	defer func() {
		if err != nil {
			for path, original := range created {
				info, e := root.Lstat(path)
				if !errors.Is(e, os.ErrNotExist) && (e != nil || !os.SameFile(info, original) || root.Remove(path) != nil) {
					err = errors.Join(err, fmt.Errorf("check %s manually, cleanup incomplete", path))
				}
			}
		}
	}()
	for _, file := range p.Files {
		if file.Action != "create" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		content := p.MCPConfig
		if file.Path == skill {
			content = skills.LazyDB
		}
		info, err := createAgentFile(root, file.Path, content)
		if err != nil {
			return fmt.Errorf("cannot create %s safely, check permissions and repeat the preview", file.Path)
		}
		created[file.Path] = info
	}
	return ctx.Err()
}

// Link a complete private file into place without replacing a concurrent
// writer. Keep both names under the pinned project directory.
func createAgentFile(root *os.Root, path, content string) (os.FileInfo, error) {
	if err := root.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	temp := ".lazydb-init-" + rand.Text()
	f, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	defer root.Remove(temp)
	info, statErr := f.Stat()
	_, writeErr := f.WriteString(content)
	if err := errors.Join(statErr, writeErr, f.Close()); err != nil {
		return nil, err
	}
	if current, err := root.Lstat(temp); err != nil || !os.SameFile(current, info) {
		return nil, errors.New("staged file changed")
	}
	if err := root.Link(temp, path); err != nil {
		return nil, err
	}
	if current, err := root.Lstat(path); err != nil || !os.SameFile(current, info) {
		return nil, errors.New("published file changed")
	}
	return info, nil
}
