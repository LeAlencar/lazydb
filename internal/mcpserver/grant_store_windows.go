package mcpserver

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// Windows inherits the operator's directory ACL. Reject reparse points.
func grantPrivate(info os.FileInfo) bool {
	return info.Sys().(*syscall.Win32FileAttributeData).FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

func grantDirectoryID(root *os.Root) (string, error) {
	dir, err := root.Open(".")
	if err != nil {
		return "", errGrantReport
	}
	defer dir.Close()
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(windows.Handle(dir.Fd()), &info) != nil ||
		info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return "", errGrantReport
	}
	return fmt.Sprintf("%x:%x:%x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow), nil
}

func tryGrantLock(f *os.File) (bool, error) {
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
	if err == windows.ERROR_LOCK_VIOLATION {
		return false, nil
	}
	return err == nil, err
}
