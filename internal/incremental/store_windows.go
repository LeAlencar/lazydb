package incremental

import (
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// Files inherit the operator's directory ACL. Reject reparse points.
func private(info os.FileInfo) bool {
	return info.Sys().(*syscall.Win32FileAttributeData).FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

func fileID(path string, info os.FileInfo) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", errProfile
	}
	defer f.Close()
	var id syscall.ByHandleFileInformation
	if current, err := f.Stat(); err != nil || !os.SameFile(info, current) ||
		syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &id) != nil {
		return "", errProfile
	}
	return fmt.Sprintf("%d:%d:%d", id.VolumeSerialNumber, id.FileIndexHigh, id.FileIndexLow), nil
}

func tryLock(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
}

// Windows has no directory fsync. File contents are flushed before publication.
func syncDir(*os.Root) error { return nil }
