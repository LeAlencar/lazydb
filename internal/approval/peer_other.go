//go:build !linux && !darwin

package approval

import "net"

func privateDir(string) bool      { return false }
func sameUser(*net.UnixConn) bool { return false }
