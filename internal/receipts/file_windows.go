package receipts

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// Inherit the user's configuration directory ACL and reject reparse points.
func private(info os.FileInfo) bool {
	return info.Sys().(*syscall.Win32FileAttributeData).FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

// FileInfo on Windows exposes size and modification time but no file index.
func identity(os.FileInfo) string { return "" }
