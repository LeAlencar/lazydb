package releasefile

const (
	MaxChecksums = 16 << 10
	MaxArchive   = 96 << 20
)

func Name(tag, goos, arch string) string {
	ext := ".tar.gz"
	if goos == "windows" {
		ext = ".zip"
	}
	return "lazydb_" + tag + "_" + goos + "_" + arch + ext
}

// Marker is set at link time only for standalone release builds.
func Marker(tag, goos, arch string) string {
	return "lazydb-standalone/" + tag + "/" + goos + "-" + arch + "/"
}
