package database

import (
	"database/sql/driver"
	"errors"
	"net"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

// IsUnavailable reports whether err says the database cannot serve now, for
// a while, rather than that the query is wrong: the app answers it with 503,
// which the client may retry, and not with 500. They are:
//   - a connection that could not be made or was lost: refused, unreachable,
//     reset (a net.OpError), or broken in the middle (driver.ErrBadConn,
//     mysql.ErrInvalidConn);
//   - a server shutting down, starting or in recovery, or that killed the
//     connection: PostgreSQL 57P01 to 57P03 and class 08, MySQL and MariaDB
//     1053;
//   - a server out of connections or of resources: PostgreSQL class 53
//     (53300 too_many_connections), MySQL and MariaDB 1040, 1203 and 1226.
//
// A failure of the query itself, such as a syntax error or a broken
// constraint, is not: it is a bug, or an error the app maps on its own.
func IsUnavailable(err error) bool {
	if err == nil {
		return false
	}
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		return strings.HasPrefix(pgErr.Code, "08") || strings.HasPrefix(pgErr.Code, "53") ||
			pgErr.Code == "57P01" || pgErr.Code == "57P02" || pgErr.Code == "57P03"
	}
	if myErr, ok := errors.AsType[*mysql.MySQLError](err); ok {
		switch myErr.Number {
		case 1040, 1053, 1203, 1226:
			return true
		}
		return false
	}
	if _, ok := errors.AsType[*pgconn.ConnectError](err); ok {
		return true
	}
	if _, ok := errors.AsType[*net.OpError](err); ok {
		return true
	}
	return errors.Is(err, driver.ErrBadConn) || errors.Is(err, mysql.ErrInvalidConn)
}
