//go:build unix

package mcpserver

import (
	"fmt"
	"os"
	"syscall"
)

func grantPrivate(info os.FileInfo) bool {
	stat := info.Sys().(*syscall.Stat_t)
	return int(stat.Uid) == os.Geteuid() && info.Mode().Perm()&0077 == 0 && (info.IsDir() || stat.Nlink == 1)
}

func grantDirectoryID(root *os.Root) (string, error) {
	info, err := root.Stat(".")
	if err != nil || !grantPrivate(info) {
		return "", errGrantReport
	}
	stat := info.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%x:%x", stat.Dev, stat.Ino), nil
}
