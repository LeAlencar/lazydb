//go:build linux || darwin

package approval

import (
	"bufio"
	"context"
	"crypto/sha256"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testDir(t *testing.T) string {
	t.Helper()
	// Keep the Unix socket below the path length limit.
	dir, err := os.MkdirTemp("", "ldb-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestApprovalSocketPrivacy(t *testing.T) {
	dir := testDir(t)
	if err := os.Symlink(dir, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{".", filepath.Join(dir, "link")} {
		if _, err := Listen(t.Context(), path); err == nil {
			t.Fatal("unsafe inbox directory")
		}
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := NewClient(dir); err == nil {
		t.Fatal("public directory")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	b, err := Listen(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	path, _ := socket(dir)
	if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0600 {
		t.Fatal("unsafe socket")
	}
	if _, err := Listen(t.Context(), dir); err == nil {
		t.Fatal("replaced an active inbox")
	}
	c, err := NewClient(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	op := Operation{Tool: "query", SQL: "SELECT 1"}
	done := make(chan bool, 1)
	go func() { done <- c.Approve(ctx, op) }()
	select {
	case <-b.Events:
	case <-ctx.Done():
		t.Fatal("missing request")
	}
	b.Close()
	if <-done || c.Approve(ctx, op) {
		t.Fatal("disconnected inbox granted access")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || entries[0].Name() != "link" {
		t.Fatal("left review data or socket behind")
	}
}

func TestApprovalReplay(t *testing.T) {
	dir := testDir(t)
	path, _ := socket(dir)
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	// Capture a real response, then send it for identical and changed calls
	// in the original and a new session.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, _ := NewClient(dir)
	var replay [sha256.Size]byte
	for i := range 4 {
		if i == 3 {
			c, _ = NewClient(dir)
		}
		op := Operation{Tool: "query", SQL: "SELECT 1"}
		if i == 2 {
			op.SQL = "SELECT 2"
		}
		done := make(chan bool, 1)
		go func() { done <- c.Approve(ctx, op) }()
		if err := l.(*net.UnixListener).SetDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		conn, err := l.Accept()
		if err != nil {
			t.Fatal(err)
		}
		line, err := bufio.NewReader(conn).ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			replay = sha256.Sum256(line[:len(line)-1])
		}
		if _, err := conn.Write(replay[:]); err != nil {
			t.Fatal(err)
		}
		conn.Close()
		if <-done != (i == 0) {
			t.Fatal("decision was not single-use")
		}
	}
	if c.Approve(ctx, Operation{Tool: "query", SQL: strings.Repeat("x", maxFrame)}) {
		t.Fatal("oversized frame")
	}
}

func TestApprovalChangedReview(t *testing.T) {
	dir := testDir(t)
	b, err := Listen(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, _ := NewClient(dir)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	for _, change := range []func(*Request){
		func(r *Request) { r.SQL = "SELECT 2" },
		func(r *Request) { r.Masks = nil },
		func(r *Request) { r.Params[0] = "v=other" },
		func(r *Request) { r.Profile = "other" },
	} {
		done := make(chan bool, 1)
		go func() {
			done <- c.Approve(ctx, Operation{Tool: "run_report", SQL: "SELECT {{v:text}}", Params: []string{"v=value"}, Masks: []string{"email"}})
		}()
		select {
		case e := <-b.Events:
			change(e.Request)
			e.Request.Decide(true)
		case <-ctx.Done():
			t.Fatal("missing request")
		}
		if <-done {
			t.Fatal("accepted an edited review")
		}
		if e := <-b.Events; !e.Removed {
			t.Fatal("expected withdrawal")
		}
	}
}
