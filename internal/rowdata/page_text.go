package rowdata

import (
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
	"unicode/utf8"
)

// Compact the in-memory index by doubling the stride. Even a file with
// billions of records needs at most 512 KiB of offsets and no sidecar.
const maxOffsets = 65536

type textPages struct {
	p            *Pager
	format       string
	parser       reader
	header       *envelope
	offsets      []int64
	stride       int
	stream       *textStream
	csv          *csv.Reader
	json         *json.Decoder
	lines        *bufio.Reader
	base, offset int64
	row          int
}

func (p *Pager) openText(ctx context.Context, format string) error {
	s := &textPages{p: p, format: format, stride: PageRows}
	p.src = s
	var bom [3]byte
	if _, err := p.file.ReadAt(bom[:], 0); err == nil && string(bom[:]) == "\xef\xbb\xbf" {
		s.offset = 3
	}
	s.reset(ctx, 0, s.offset)
	switch format {
	case "csv":
		header, err := s.csv.Read()
		if err != nil {
			return s.stream.failure(errors.New("expected a UTF-8 CSV header"))
		}
		for _, name := range header {
			if err := s.parser.column(name); err != nil {
				return err
			}
		}
		s.offset = s.base + s.csv.InputOffset()
	case "json":
		start, err := s.json.Token()
		if err != nil {
			return s.stream.failure(invalidJSON)
		}
		switch start {
		case json.Delim('{'):
			s.header = &envelope{seen: make(map[string]bool), count: -1}
			if err := s.header.fields(&s.parser, s.json); err != nil {
				return s.stream.failure(err)
			}
			if len(s.parser.result.Columns) == 0 {
				return errors.New("paged JSON needs nonempty columns before rows, reorder the result fields")
			}
			p.truncated = s.parser.result.Truncated
		case json.Delim('['):
		default:
			return invalidJSON
		}
		s.offset = s.base + s.json.InputOffset()
	case "jsonl":
	default:
		return errors.New("expected --input csv, jsonl, json or parquet")
	}
	p.columns = s.parser.result.Columns
	s.offsets = make([]int64, 1, maxOffsets)
	s.offsets[0] = s.offset
	return nil
}

func (s *textPages) close() {}

func (s *textPages) reset(ctx context.Context, row int, offset int64) {
	s.row, s.base, s.offset = row, offset, offset
	s.stream = &textStream{ctx: ctx, file: s.p.file, pos: offset, end: offset + MaxRecordBytes, csv: s.format == "csv"}
	switch s.format {
	case "csv":
		s.csv = csv.NewReader(s.stream)
		s.csv.FieldsPerRecord = len(s.p.columns)
	case "jsonl":
		s.lines = bufio.NewReader(s.stream)
	case "json":
		// Restore the decoder's nesting state at a saved offset, just
		// before the comma separating this row from its predecessor.
		prefix := ""
		if len(s.offsets) > 0 {
			prefix = "["
			if s.header != nil {
				prefix = `{"rows":[`
			}
			if row > 0 {
				prefix += "0"
			}
		}
		s.base -= int64(len(prefix))
		s.json = json.NewDecoder(io.MultiReader(strings.NewReader(prefix), s.stream))
		s.json.UseNumber()
		for s.json.InputOffset() < int64(len(prefix)) {
			if _, err := s.json.Token(); err != nil {
				s.stream.err = s.stream.failure(invalidJSON)
				break
			}
		}
	}
}

func (s *textPages) seek(ctx context.Context, start int) (int, error) {
	i := min(start/s.stride, len(s.offsets)-1)
	if s.row != start || s.stream.err != nil {
		s.reset(ctx, i*s.stride, s.offsets[i])
	}
	s.stream.ctx, s.parser.ctx = ctx, ctx
	return s.row, nil
}

func (s *textPages) next(row int) ([]string, []bool, error) {
	s.stream.end = s.offset + MaxRecordBytes
	values, nulls, err := s.record()
	if err != nil {
		s.row = -1 // A cancelled decoder may have consumed part of a record.
		return nil, nil, s.stream.failure(err)
	}
	s.row = row + 1
	s.remember()
	return values, nulls, nil
}

func (s *textPages) remember() {
	if s.row/s.stride == len(s.offsets) && s.row%s.stride == 0 {
		if len(s.offsets) == maxOffsets {
			for i := range maxOffsets / 2 {
				s.offsets[i] = s.offsets[2*i]
			}
			s.offsets = s.offsets[:maxOffsets/2]
			s.stride *= 2
		}
		s.offsets = append(s.offsets, s.offset)
	}
}

func (s *textPages) record() ([]string, []bool, error) {
	r := &s.parser
	r.result.Rows, r.result.Nulls, r.cells, r.rowOffset = nil, nil, 0, s.row
	switch s.format {
	case "csv":
		values, err := s.csv.Read()
		s.offset = s.base + s.csv.InputOffset()
		if err != nil && err != io.EOF {
			return nil, nil, errors.New("invalid CSV, check quoting and the number of fields")
		}
		return values, nil, err
	case "jsonl":
		for {
			line, err := s.lines.ReadBytes('\n')
			s.offset += int64(len(line))
			if err != nil && (err != io.EOF || len(line) == 0) {
				return nil, nil, err
			}
			if len(bytes.TrimSpace(line)) == 0 {
				s.stream.end = s.offset + MaxRecordBytes
				continue
			}
			d := decoder(line)
			if err := r.object(d); err != nil {
				return nil, nil, err
			}
			if _, err := d.Token(); err != io.EOF {
				return nil, nil, errors.New("expected one JSON object per line")
			}
			break
		}
	case "json":
		d := s.json
		if !d.More() {
			if s.header != nil {
				e := *s.header
				e.seen = maps.Clone(e.seen)
				if err := e.finish(r, d, s.row); err != nil {
					return nil, nil, err
				}
				s.p.truncated = r.result.Truncated
			} else if !expect(d, ']') {
				return nil, nil, invalidJSON
			}
			if _, err := d.Token(); err != io.EOF {
				return nil, nil, errors.New("unexpected data after JSON result")
			}
			return nil, nil, io.EOF
		}
		read := r.object
		if s.header != nil {
			read = r.positional
		}
		if err := read(d); err != nil {
			return nil, nil, err
		}
		s.offset = s.base + d.InputOffset()
	}
	s.p.columns = r.result.Columns
	return r.result.Rows[0], r.result.Nulls[0], nil
}

// Bound even a single unterminated string or multiline CSV record. Check
// UTF-8 before encoding/json can silently replace malformed input. A partial
// rune at a read boundary is read again with the next chunk.
type textStream struct {
	ctx         context.Context
	file        io.ReaderAt
	pos, end    int64
	csv, quoted bool
	commas      int
	err         error
}

func (s *textStream) failure(fallback error) error {
	if s.err != nil {
		return s.err
	}
	return fallback
}

func (s *textStream) Read(b []byte) (int, error) {
	if err := s.ctx.Err(); err != nil {
		s.err = err
		return 0, err
	}
	if s.err != nil {
		return 0, s.err
	}
	n, err := s.file.ReadAt(b[:min(int64(len(b)), max(1, s.end-s.pos))], s.pos)
	if s.pos+int64(n) > s.end {
		s.err = fmt.Errorf("record exceeds %d bytes, shorten the record", MaxRecordBytes)
		return 0, s.err
	}
	if err != nil && err != io.EOF {
		s.err = errors.New("cannot read input file")
		return 0, s.err
	}
	if !utf8.Valid(b[:n]) {
		i := 0
		for i < n {
			r, size := utf8.DecodeRune(b[i:n])
			if r == utf8.RuneError && size == 1 {
				break
			}
			i += size
		}
		if err == nil && !utf8.FullRune(b[i:n]) && i > 0 {
			n = i
		} else {
			s.err = errors.New("row data must be UTF-8")
			n = i
		}
	}
	if s.csv {
	scan:
		for i, c := range b[:n] {
			switch c {
			case '"':
				s.quoted = !s.quoted
			case '\n':
				if !s.quoted {
					s.commas = 0
				}
			case ',':
				if !s.quoted {
					s.commas++
					if s.commas >= MaxColumns {
						s.err = fmt.Errorf("CSV exceeds %d columns", MaxColumns)
						n = i
						break scan
					}
				}
			}
		}
	}
	s.pos += int64(n)
	return n, s.failure(err)
}
