package update

import (
	"bytes"
	"context"
	"debug/buildinfo"
	"errors"

	"github.com/lealencar/lazydb/internal/releasefile"
)

var errBinary = errors.New("executable does not match the lazydb release or platform")

// Only Linux and macOS can replace a running binary. Never unpack Windows
// ZIPs, create paths from headers, or execute the proposed replacement.
func (p platform) unpack(ctx context.Context, data []byte, tag string) ([]byte, error) {
	binary, err := releasefile.ExtractTar(ctx, data)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	info, err := buildinfo.Read(bytes.NewReader(binary))
	if err != nil || info.Path != "github.com/lealencar/lazydb/cmd/lazydb" || !bytes.Contains(binary, []byte(p.marker(tag))) {
		return nil, errBinary
	}
	settings := make(map[string]string)
	for _, s := range info.Settings {
		settings[s.Key] = s.Value
	}
	if settings["GOOS"] != p.os || settings["GOARCH"] != p.arch || settings["CGO_ENABLED"] != "0" {
		return nil, errBinary
	}
	return binary, nil
}
