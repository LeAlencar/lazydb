//go:build unix

package export

import "syscall"

// Never wait for a writer if a regular file is swapped for a FIFO.
const deliveryReadFlags = syscall.O_RDONLY | syscall.O_NONBLOCK | syscall.O_NOFOLLOW | syscall.O_NOCTTY
