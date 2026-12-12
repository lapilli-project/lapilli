package ledger

import (
	"context"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

// ErrDropped is a connection to the ledger's database that failed after it
// was made: what was sent or read over it didn't arrive, or the server, or
// a pooler before it, ended it. Its error says the server's address, or
// what the server said, which can name it: an admin's to read, as why
// connecting failed is (ErrConnect).
var ErrDropped = errors.New("the connection to the ledger's database failed")

type droppedError struct{ err error }

func (e droppedError) Error() string   { return ErrDropped.Error() + ": " + e.err.Error() }
func (e droppedError) Unwrap() []error { return []error{ErrDropped, e.err} }

// dropped is err as a connection's failure is said, when it is one
// (ErrDropped); else err as it is, among them what database/sql tells by
// its value (io.EOF, a row read past the last; driver.ErrBadConn, a
// connection to leave and take another), a context's end, and a
// statement the server refused.
func dropped(err error) error {
	if err == nil || err == io.EOF || errors.Is(err, driver.ErrBadConn) {
		return err
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		// A connection exception (08), the server stopping or starting
		// (57P), or an error that ends the session.
		if strings.HasPrefix(pe.Code, "08") || strings.HasPrefix(pe.Code, "57P") || pe.Severity == "FATAL" || pe.Severity == "PANIC" {
			return droppedError{err}
		}
		return err
	}
	var op *net.OpError
	// "conn closed" is all pgx says of some cut while it waited: the error
	// it got is gone, and the type of this one isn't exported.
	if errors.As(err, &op) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) || strings.HasSuffix(err.Error(), "conn closed") {
		return droppedError{err}
	}
	return err
}

// connTx, connStmt and connRows are pgx's, saying a connection's failure as one
// (dropped), as pgConn's own methods do.
type connTx struct{ driver.Tx }

func (t connTx) Commit() error   { return dropped(t.Tx.Commit()) }
func (t connTx) Rollback() error { return dropped(t.Tx.Rollback()) }

type connStmt struct{ *stdlib.Stmt }

func (s connStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	r, err := s.Stmt.ExecContext(ctx, args)
	return r, dropped(err)
}

func (s connStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	return rowsOf(s.Stmt.QueryContext(ctx, args))
}

type connRows struct{ *stdlib.Rows }

func (r connRows) Next(dest []driver.Value) error { return dropped(r.Rows.Next(dest)) }
func (r connRows) Close() error                   { return dropped(r.Rows.Close()) }

// rowsOf is a query's answer as connRows.
func rowsOf(rows driver.Rows, err error) (driver.Rows, error) {
	if err != nil {
		return nil, dropped(err)
	}
	if r, ok := rows.(*stdlib.Rows); ok {
		return connRows{r}, nil
	}
	return rows, nil
}
