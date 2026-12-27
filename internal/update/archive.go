package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"debug/buildinfo"
	"errors"
	"io"
)

const (
	maxBinary   = 192 << 20
	maxDocument = 2 << 20
)

var errArchive = errors.New("invalid or oversized lazydb release archive")
var errBinary = errors.New("executable does not match the lazydb release or platform")

type cancellableReader struct {
	ctx context.Context
	src io.Reader
}

func (r cancellableReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(b[:min(len(b), 32<<10)])
}

// Only Linux and macOS can replace a running binary. Never unpack Windows
// ZIPs, create paths from headers, or execute the proposed replacement.
func (p platform) unpack(ctx context.Context, data []byte, tag string) ([]byte, error) {
	binary, err := extract(ctx, data)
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

func extract(ctx context.Context, data []byte) ([]byte, error) {
	src := bytes.NewReader(data)
	gz, err := gzip.NewReader(src)
	if err != nil {
		return nil, errArchive
	}
	defer gz.Close()
	gz.Multistream(false)
	stream := &io.LimitedReader{R: cancellableReader{ctx, gz}, N: maxBinary + 3*maxDocument + 32<<10}
	tr := tar.NewReader(stream)
	files := map[string]int64{"lazydb": maxBinary, "LICENSE": maxDocument, "README.md": maxDocument, "config.example.json": maxDocument}
	var binary []byte
	var padding int64
	for len(files) > 0 {
		before := stream.N
		h, err := tr.Next()
		// Exactly one 512-byte header per file. Reject hidden PAX/GNU
		// extension records as well as links and duplicate names.
		if err != nil || before-stream.N != padding+512 || h.Typeflag != tar.TypeReg ||
			h.Linkname != "" || h.Size <= 0 || h.Size > files[h.Name] {
			return nil, errArchive
		}
		delete(files, h.Name)
		padding = (512 - h.Size%512) % 512
		if h.Name == "lazydb" {
			if h.Mode&0111 == 0 {
				return nil, errArchive
			}
			binary = make([]byte, h.Size)
			_, err = io.ReadFull(tr, binary)
		} else {
			_, err = io.Copy(io.Discard, tr)
		}
		if err != nil {
			return nil, errArchive
		}
	}
	// Consume the end blocks and optional zero padding through the gzip CRC.
	// A second tar entry set or compressed member must not be ignored.
	tail, err := io.ReadAll(io.LimitReader(stream, 16<<10))
	if err != nil || len(tail) >= 16<<10 || int64(len(tail)) < padding+1024 ||
		len(bytes.Trim(tail, "\x00")) != 0 || src.Len() != 0 {
		return nil, errArchive
	}
	return binary, nil
}
