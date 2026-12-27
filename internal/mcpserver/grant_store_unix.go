//go:build unix

package mcpserver

import (
	"os"
	"syscall"
)

func grantPrivate(info os.FileInfo) bool {
	stat := info.Sys().(*syscall.Stat_t)
	return int(stat.Uid) == os.Geteuid() && info.Mode().Perm()&0077 == 0 && (info.IsDir() || stat.Nlink == 1)
}
