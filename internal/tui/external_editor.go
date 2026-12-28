package tui

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/kballard/go-shellquote"
)

const maxEditorBytes = 1 << 20

// Bubble Tea runs the command with the terminal released. Keep all file I/O
// inside Run so even a dropped command or callback leaves no draft behind.
type externalEditor struct {
	*exec.Cmd
	tab           *workspace
	buffer        *sqlBuffer
	before, after string
}

type editorDone struct {
	editor *externalEditor
	err    error
}

func (m *Model) editExternally() tea.Cmd {
	if m.editor != nil {
		return nil
	}
	command := strings.TrimSpace(os.Getenv("VISUAL"))
	if command == "" {
		command = strings.TrimSpace(os.Getenv("EDITOR"))
	}
	args, err := shellquote.Split(command)
	if err != nil || len(args) == 0 || args[0] == "" {
		m.notify("External editor", "Set VISUAL or EDITOR to an editor command, such as nvim.")
		return nil
	}
	cmd := exec.CommandContext(m.session, args[0], args[1:]...)
	if cmd.Err != nil {
		m.notify("External editor", "Cannot find the editor. Check VISUAL or EDITOR.")
		return nil
	}
	// Only the parent should resume the terminal session.
	cmd.Env = slices.DeleteFunc(cmd.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return strings.EqualFold(name, ansi.ProgramResumeTokenEnv) || strings.EqualFold(name, "LAZYDB_DSN")
	})
	e := &externalEditor{Cmd: cmd, tab: m.workspace, buffer: m.sqlBuffer, before: m.queryeditor.SQL()}
	if len(e.before) > maxEditorBytes {
		m.notify("External editor", "The draft exceeds 1 MiB.")
		return nil
	}
	m.editor = e
	return tea.Exec(e, func(err error) tea.Msg { return editorDone{e, err} })
}

func (e *externalEditor) SetStdin(r io.Reader)  { e.Stdin = r }
func (e *externalEditor) SetStdout(w io.Writer) { e.Stdout = w }
func (e *externalEditor) SetStderr(w io.Writer) { e.Stderr = w }

var (
	errEditorFile    = errors.New("Cannot create or read the private SQL file.")
	errEditorSize    = errors.New("The edited file exceeds 1 MiB.")
	errEditorCleanup = errors.New("Cannot remove the temporary editor directory.")
)

func (e *externalEditor) Run() (err error) {
	// A private directory also protects backups and atomic replacement saves.
	base, err := filepath.Abs(os.TempDir())
	if err != nil {
		return errEditorFile
	}
	dir, err := os.MkdirTemp(base, "lazydb-editor-*")
	if err != nil {
		return errEditorFile
	}
	defer func() {
		if os.RemoveAll(dir) != nil {
			err = errEditorCleanup
		}
	}()
	path := filepath.Join(dir, "draft.sql")
	if os.WriteFile(path, []byte(e.before), 0600) != nil {
		return errEditorFile
	}
	e.Args = append(e.Args, path)
	if err := e.Cmd.Run(); err != nil {
		return err
	}

	// Reopen by name because an editor may rename its save into place.
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return errEditorFile
	}
	f, err := os.Open(path)
	if err != nil {
		return errEditorFile
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		return errEditorFile
	}
	data, err := io.ReadAll(io.LimitReader(f, maxEditorBytes+1))
	if err != nil {
		return errEditorFile
	}
	if len(data) > maxEditorBytes {
		return errEditorSize
	}
	e.after = strings.ReplaceAll(string(data), "\r\n", "\n")
	return nil
}

func (m *Model) finishEditor(msg editorDone) tea.Cmd {
	e := msg.editor
	if e != m.editor || e == nil {
		return nil
	}
	m.editor = nil
	if e.tab != m.workspace || e.buffer != m.sqlBuffer || e.tab.session.Err() != nil || m.dialog != nil {
		return nil
	}
	switch {
	case msg.err != nil:
		// Process and terminal errors can include paths or command arguments.
		reason := "Editor cancelled or failed."
		switch msg.err {
		case errEditorFile, errEditorSize, errEditorCleanup:
			reason = msg.err.Error()
		}
		m.notify("External editor", reason+" Draft unchanged.")
	case e.before == e.after:
		return nil
	case m.queryeditor.SQL() != e.before:
		m.notify("External editor", "The draft changed. External edits were discarded.")
	case !m.queryeditor.ReplaceDraft(e.after):
		m.notify("External editor", "Use UTF-8, spaces instead of tabs and at most 10,000 lines. Draft unchanged.")
	default:
		return m.move("j")
	}
	return nil
}
