package mcpserver

import "os"

// Windows has no directory fsync. The exporter flushes each file.
func syncExportDir(*os.Root) error { return nil }
