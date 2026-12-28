package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net"
	"syscall"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/suite"
)

type unavailableTestSuite struct {
	suite.Suite
}

func TestUnavailableTestSuite(t *testing.T) {
	suite.Run(t, new(unavailableTestSuite))
}

func (suite *unavailableTestSuite) Test_GivenTheErrorsOfADatabaseThatCannotServe_WhenIsUnavailable_ThenTrue() {
	for name, err := range map[string]error{
		"postgres too many connections": &pgconn.PgError{Code: "53300"},
		"postgres out of memory":        &pgconn.PgError{Code: "53200"},
		"postgres connection failure":   &pgconn.PgError{Code: "08006"},
		"postgres admin shutdown":       &pgconn.PgError{Code: "57P01"},
		"postgres crash shutdown":       &pgconn.PgError{Code: "57P02"},
		"postgres cannot connect now":   &pgconn.PgError{Code: "57P03"},
		"mysql too many connections":    &mysql.MySQLError{Number: 1040},
		"mysql shutdown in progress":    &mysql.MySQLError{Number: 1053},
		"mysql max_user_connections":    &mysql.MySQLError{Number: 1203},
		"mysql user limit reached":      &mysql.MySQLError{Number: 1226},
		"connection refused":            &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED},
		"connection reset":              &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET},
		"bad connection":                driver.ErrBadConn,
		"mysql invalid connection":      mysql.ErrInvalidConn,
		"wrapped by a repository":       fmt.Errorf("find user: %w", &pgconn.PgError{Code: "53300"}),
		"wrapped twice":                 fmt.Errorf("login: %w", fmt.Errorf("find user: %w", driver.ErrBadConn)),
	} {
		suite.True(IsUnavailable(err), name)
	}
}

func (suite *unavailableTestSuite) Test_GivenOtherErrors_WhenIsUnavailable_ThenFalse() {
	for name, err := range map[string]error{
		"nil":                         nil,
		"no rows":                     sql.ErrNoRows,
		"canceled":                    context.Canceled,
		"deadline":                    context.DeadlineExceeded,
		"postgres unique violation":   &pgconn.PgError{Code: "23505"},
		"postgres syntax error":       &pgconn.PgError{Code: "42601"},
		"postgres query canceled":     &pgconn.PgError{Code: "57014"},
		"mysql duplicate entry":       &mysql.MySQLError{Number: 1062},
		"mysql syntax error":          &mysql.MySQLError{Number: 1064},
		"another error":               errors.New("boom"),
		"a postgres error over a net": fmt.Errorf("%w: %w", &pgconn.PgError{Code: "23505"}, &net.OpError{Op: "read"}),
		"a mysql error over a net":    fmt.Errorf("%w: %w", &mysql.MySQLError{Number: 1062}, &net.OpError{Op: "read"}),
	} {
		suite.False(IsUnavailable(err), name)
	}
}

// A database on a closed port: the error of OpenDB, as the one of a query
// when the server is down.
func (suite *unavailableTestSuite) Test_GivenADatabaseThatIsDown_WhenItIsOpened_ThenTheErrorIsUnavailable() {
	for _, dbType := range []string{Postgres, Mysql, MariaDB} {
		_, err := OpenDB(unreachable(dbType), "gorm")

		suite.Require().Error(err, dbType)
		suite.True(IsUnavailable(err), "%s: %v", dbType, err)
	}
}
