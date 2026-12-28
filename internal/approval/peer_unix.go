//go:build linux || darwin

package approval

import (
	"net"
	"os"
	"syscall"
)

func privateDir(dir string) bool {
	info, err := os.Lstat(dir)
	return err == nil && info.IsDir() && info.Mode().Perm()&0077 == 0 && int(info.Sys().(*syscall.Stat_t).Uid) == os.Geteuid()
}

func sameUser(conn *net.UnixConn) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	var ok bool
	return raw.Control(func(fd uintptr) { ok = peerUID(int(fd)) == os.Geteuid() }) == nil && ok
}
