package ledger

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/stdlib"
)

// What a connection made fails with is ErrDropped, keeping what it was;
// what a statement is refused for, a context's end and what database/sql
// tells by its value are as they were.
func TestDropped(t *testing.T) {
	reset := &net.OpError{Op: "read", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(10, 1, 2, 3), Port: 5432}, Err: syscall.ECONNRESET}
	for name, c := range map[string]struct {
		err   error
		drops bool
	}{
		"a reset":                    {reset, true},
		"the server gone":            {io.ErrUnexpectedEOF, true},
		"a closed connection":        {net.ErrClosed, true},
		"pgx's closed connection":    {errors.New("conn closed"), true},
		"the server stopping":        {&pgconn.PgError{Severity: "FATAL", Code: "57P01", Message: "terminating"}, true},
		"a pooler's connection lost": {&pgconn.PgError{Severity: "ERROR", Code: "08006", Message: "no route to db.example"}, true},
		"a session ended":            {&pgconn.PgError{Severity: "FATAL", Code: "53300", Message: "too many clients"}, true},
		"a key taken":                {&pgconn.PgError{Severity: "ERROR", Code: "23505", Message: "duplicate key"}, false},
		"a lock waited for":          {&pgconn.PgError{Severity: "ERROR", Code: "55P03", Message: "lock timeout"}, false},
		"a context's end":            {context.DeadlineExceeded, false},
		"a context cancelled":        {context.Canceled, false},
		"a bad connection":           {driver.ErrBadConn, false},
		"the last row":               {io.EOF, false},
		"another":                    {errors.New("unable to encode"), false},
	} {
		got := dropped(c.err)
		if errors.Is(got, ErrDropped) != c.drops {
			t.Errorf("%s: %v", name, got)
			continue
		}
		if !errors.Is(got, c.err) || !c.drops && got != c.err {
			t.Errorf("%s: lost what it was: %v", name, got)
		}
		if c.drops && got.Error() != ErrDropped.Error()+": "+c.err.Error() {
			t.Errorf("%s: says %q", name, got)
		}
	}
	if dropped(nil) != nil {
		t.Error("nothing is something")
	}
}

// pgx's own errors, of a server that ends a statement's connection, as they
// come through the ledger's connector: each way a statement is sent.
func TestDroppedConnection(t *testing.T) {
	for name, send := range map[string]func(ctx context.Context, db *sql.DB) error{
		"a write": func(ctx context.Context, db *sql.DB) error {
			_, err := db.ExecContext(ctx, "DELETE FROM x")
			return err
		},
		"a read": func(ctx context.Context, db *sql.DB) error {
			var n int
			return db.QueryRowContext(ctx, "SELECT ?", 1).Scan(&n)
		},
		"a statement prepared": func(ctx context.Context, db *sql.DB) error {
			_, err := db.PrepareContext(ctx, "SELECT 1")
			return err
		},
		"a transaction": func(ctx context.Context, db *sql.DB) error {
			_, err := db.BeginTx(ctx, nil)
			return err
		},
	} {
		for how, answer := range map[string]pgproto3.BackendMessage{
			"cut":   nil,
			"ended": &pgproto3.ErrorResponse{Severity: "FATAL", SeverityUnlocalized: "FATAL", Code: "57P01", Message: "terminating connection"},
		} {
			t.Run(name+", "+how, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				cfg, err := pgx.ParseConfig("postgres://u:p@" + endingServer(t, answer) + "/d?sslmode=disable")
				if err != nil {
					t.Fatal(err)
				}
				db := sql.OpenDB(pgConnector{stdlib.GetConnector(*cfg), nil, 10 * time.Second})
				defer db.Close()
				err = send(ctx, db)
				if !errors.Is(err, ErrDropped) || !strings.HasPrefix(err.Error(), ErrDropped.Error()+": ") {
					t.Errorf("%v", err)
				}
			})
		}
	}
}

// endingServer is a server that lets a connection in, and at its first
// statement sends answer, if any, and closes it.
func endingServer(t *testing.T, answer pgproto3.BackendMessage) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				b := pgproto3.NewBackend(c, c)
				if _, err := b.ReceiveStartupMessage(); err != nil {
					return
				}
				b.Send(&pgproto3.AuthenticationOk{})
				b.Send(&pgproto3.ParameterStatus{Name: "standard_conforming_strings", Value: "on"})
				b.Send(&pgproto3.ParameterStatus{Name: "client_encoding", Value: "UTF8"})
				b.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
				if b.Flush() != nil {
					return
				}
				if _, err := b.Receive(); err != nil {
					return
				}
				if answer != nil {
					b.Send(answer)
					b.Flush()
				}
			}()
		}
	}()
	return ln.Addr().String()
}
