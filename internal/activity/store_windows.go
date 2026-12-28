package activity

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// Windows inherits the operator's directory ACL. Reject reparse points.
func private(info os.FileInfo) bool {
	return info.Sys().(*syscall.Win32FileAttributeData).FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}
