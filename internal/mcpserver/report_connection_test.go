package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/lealencar/lazydb/internal/db"
	"github.com/lealencar/lazydb/internal/export"
)

// Script just the PostgreSQL messages used by a read-only report. Send the
// failure in wire order after a full batch and one unflushed row. No timing,
// external server or changes to an existing connection are needed.
func serveReportConnection(c net.Conn, queries *atomic.Int32) error {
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
			switch queries.Add(1) {
			case 1:
				pg.Send(&pgproto3.ErrorResponse{Severity: "FATAL", Code: "08006", Message: "private_value_row", Hint: "password=private_value_password"})
				return pg.Flush()
			case 2:
				return pg.Flush() // disconnect without even an error message
			}
			pg.Send(&pgproto3.CommandComplete{CommandTag: []byte("SELECT 257")})
			pg.Send(&pgproto3.ReadyForQuery{TxStatus: 'T'})
		case *pgproto3.Terminate:
			return nil
		}
	}
}

func TestReportConnectionLoss(t *testing.T) {
	_, dir := reportFixtures(t, "SELECT secret FROM orders")
	t.Setenv("PGSERVICE", "")
	t.Setenv("PGPASSFILE", filepath.Join(t.TempDir(), "unused"))
	// The connection fails at the row limit, before the lookahead can
	// distinguish an exact result from a truncated one.
	p := loadPolicy(t, strings.Replace(reportsPolicy(dir), "max_rows=2", "max_rows=257", 1))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var queries atomic.Int32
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
				if err := serveReportConnection(c, &queries); err != nil {
					t.Errorf("report fixture: %v", err)
				}
			})
		}
	})
	t.Cleanup(func() {
		listener.Close()
		server.Wait()
	})

	// A leaked transaction or pool slot would block the second request.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dsn := "postgres://reader:private_value_password@" + listener.Addr().String() +
		"/fixture?sslmode=disable&sslrootcert=&target_session_attrs=any&pool_max_conns=1"
	pool, err := db.Open(ctx, dsn, true)
	if err != nil {
		t.Fatal("could not open the report fixture")
	}
	t.Cleanup(pool.Close)
	s, _ := connectPolicy(t, pool, 5*time.Second, p)
	in := args{"name": "orders"}
	checkToolError(t, s, "run_report", in, "connection_failed", "reconnect")
	assertEmpty(t, dir)
	// Without a typed server error, don't guess at a retry action.
	checkToolError(t, s, "run_report", in, "operation_failed", "stop")
	assertEmpty(t, dir)

	var receipt export.Summary
	raw := call(t, s, "run_report", in, false)
	if json.Unmarshal([]byte(raw), &receipt) != nil || receipt.RowCount != 257 || receipt.Truncated ||
		len(receipt.Files) != 3 || queries.Load() != 3 || strings.Contains(raw, "private_value") {
		t.Fatal("expected a fresh receipt after reconnection")
	}
	data, err := os.ReadFile(filepath.Join(dir, receipt.Files[0]))
	if err != nil || bytes.Count(data, []byte("[REDACTED]")) != 257 || bytes.Contains(data, []byte("private_value")) {
		t.Fatal("missing or unmasked rows after reconnection")
	}
}
