// Package reportpg simulates a PostgreSQL source for streaming report tests.
package reportpg

import (
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgproto3"
)

type End int

const (
	Complete End = iota
	Fatal
	Disconnect
	Stall
)

type Source struct {
	DSN     string
	queries atomic.Int32
}

func (s *Source) Queries() int32 { return s.queries.Load() }

// Start streams 257 synthetic rows per query, then calls end with the
// one-based query number before sending any completion or error message.
func Start(t *testing.T, end func(int32) End) *Source {
	t.Helper()
	t.Setenv("PGSERVICE", "")
	t.Setenv("PGPASSFILE", filepath.Join(t.TempDir(), "unused"))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var source Source
	var server sync.WaitGroup
	server.Go(func() {
		for {
			c, err := listener.Accept()
			if err != nil {
				if !errors.Is(err, net.ErrClosed) {
					t.Errorf("accept: %v", err)
				}
				return
			}
			server.Go(func() {
				if err := source.serve(c, end); err != nil {
					t.Errorf("report fixture: %v", err)
				}
			})
		}
	})
	t.Cleanup(func() {
		listener.Close()
		server.Wait()
	})

	source.DSN = "postgres://reader:private_value_password@" + listener.Addr().String() +
		"/fixture?sslmode=disable&sslrootcert=&target_session_attrs=any&pool_max_conns=1"
	return &source
}

// Script just the PostgreSQL messages used by a read-only report. Send the
// failure in wire order after a full batch and one unflushed row. No timing,
// external server or changes to an existing connection are needed.
func (s *Source) serve(c net.Conn, end func(int32) End) error {
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return err
	}
	pg := pgproto3.NewBackend(c, c)
	startup, err := pg.ReceiveStartupMessage()
	if err != nil {
		return err
	}
	// pgx may open a separate connection to cancel after an unexpected EOF.
	if _, ok := startup.(*pgproto3.CancelRequest); ok {
		return nil
	}
	pg.Send(&pgproto3.AuthenticationOk{})
	pg.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
	for {
		if err := pg.Flush(); err != nil {
			return err
		}
		msg, err := pg.Receive()
		if err != nil {
			return err
		}
		switch m := msg.(type) {
		case *pgproto3.Query:
			switch strings.ToLower(m.String) {
			case "-- ping":
				pg.Send(&pgproto3.EmptyQueryResponse{})
				pg.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
			case "begin read only":
				pg.Send(&pgproto3.CommandComplete{CommandTag: []byte("BEGIN")})
				pg.Send(&pgproto3.ReadyForQuery{TxStatus: 'T'})
			case "rollback":
				pg.Send(&pgproto3.CommandComplete{CommandTag: []byte("ROLLBACK")})
				pg.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
			default:
				return errors.New("unexpected simple query")
			}
		case *pgproto3.Sync:
			pg.Send(&pgproto3.ParseComplete{})
			pg.Send(&pgproto3.BindComplete{})
			pg.Send(&pgproto3.RowDescription{Fields: []pgproto3.FieldDescription{{Name: []byte("secret"), DataTypeOID: 25}}})
			for range 257 {
				pg.Send(&pgproto3.DataRow{Values: [][]byte{[]byte("private_value_row")}})
			}
			if err := pg.Flush(); err != nil {
				return err
			}
			switch end(s.queries.Add(1)) {
			case Fatal:
				pg.Send(&pgproto3.ErrorResponse{Severity: "FATAL", Code: "08006", Message: "private_value_row", Hint: "password=private_value_password"})
				return pg.Flush()
			case Disconnect:
				return nil
			case Stall:
				// Leave the query unfinished until the client cancels.
				continue
			}
			pg.Send(&pgproto3.CommandComplete{CommandTag: []byte("SELECT 257")})
			pg.Send(&pgproto3.ReadyForQuery{TxStatus: 'T'})
		case *pgproto3.Terminate:
			return nil
		}
	}
}
