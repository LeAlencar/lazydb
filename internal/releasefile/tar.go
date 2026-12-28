// Package releasefile describes the standalone archives produced by make dist.
package releasefile

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
)

const (
	MaxBinary   = 192 << 20
	MaxDocument = 2 << 20
)

var ErrArchive = errors.New("invalid or oversized lazydb release archive")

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

// ExtractTar checks the complete archive and returns only the executable bytes.
func ExtractTar(ctx context.Context, data []byte) ([]byte, error) {
	src := bytes.NewReader(data)
	gz, err := gzip.NewReader(src)
	if err != nil {
		return nil, ErrArchive
	}
	defer gz.Close()
	gz.Multistream(false)
	stream := &io.LimitedReader{R: cancellableReader{ctx, gz}, N: MaxBinary + 3*MaxDocument + 32<<10}
	tr := tar.NewReader(stream)
	files := map[string]int64{"lazydb": MaxBinary, "LICENSE": MaxDocument, "README.md": MaxDocument, "config.example.json": MaxDocument}
	var binary []byte
	var padding int64
	for len(files) > 0 {
		before := stream.N
		h, err := tr.Next()
		// Exactly one 512-byte header per file. Reject hidden PAX/GNU
		// extension records as well as links and duplicate names.
		if err != nil || before-stream.N != padding+512 || h.Typeflag != tar.TypeReg ||
			h.Linkname != "" || h.Size <= 0 || h.Size > files[h.Name] {
			return nil, ErrArchive
		}
		delete(files, h.Name)
		padding = (512 - h.Size%512) % 512
		if h.Name == "lazydb" {
			if h.Mode&0111 == 0 {
				return nil, ErrArchive
			}
			binary = make([]byte, h.Size)
			_, err = io.ReadFull(tr, binary)
		} else {
			_, err = io.Copy(io.Discard, tr)
		}
		if err != nil {
			return nil, ErrArchive
		}
	}
	// Consume the end blocks and optional zero padding through the gzip CRC.
	// A second tar entry set or compressed member must not be ignored.
	tail, err := io.ReadAll(io.LimitReader(stream, 16<<10))
	if err != nil || len(tail) >= 16<<10 || int64(len(tail)) < padding+1024 ||
		len(bytes.Trim(tail, "\x00")) != 0 || src.Len() != 0 {
		return nil, ErrArchive
	}
	return binary, nil
}
