package database

import (
	"net/url"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/suite"
)

type dsnTestSuite struct {
	suite.Suite
}

func TestDsnTestSuite(t *testing.T) {
	suite.Run(t, new(dsnTestSuite))
}

func settings(dbType string) Settings {
	return Settings{Type: dbType, Host: "localhost", Port: "5432", User: "root", Password: "secret", Name: "shipwave", SSLMode: "disable"}
}

func (suite *dsnTestSuite) TestPostgresDSN() {
	suite.Equal(
		"host='localhost' port='5432' user='root' dbname='shipwave' sslmode='disable' timezone=utc connect_timeout=5 password='secret'",
		settings(Postgres).DSN(),
	)
}

// The DSN is read the way pgx reads it, with every setting where it belongs.
func (suite *dsnTestSuite) TestPostgresDSNParses() {
	cfg, err := pgx.ParseConfig(settings(Postgres).DSN())

	suite.Require().NoError(err)
	suite.Equal("localhost", cfg.Host)
	suite.Equal(uint16(5432), cfg.Port)
	suite.Equal("root", cfg.User)
	suite.Equal("secret", cfg.Password)
	suite.Equal("shipwave", cfg.Database)
	suite.Nil(cfg.TLSConfig, "sslmode=disable")
	suite.Equal("utc", cfg.RuntimeParams["timezone"])
	suite.Equal(ConnectTimeout, cfg.ConnectTimeout)
}

// A password with spaces, quotes or backslashes is one value: it cannot end
// early or add another setting.
func (suite *dsnTestSuite) TestPostgresDSNQuotesTheValues() {
	for _, password := range []string{"p@ss w:rd", `it's`, `back\slash`, "x sslmode=disable", `'`, `\'`} {
		s := settings(Postgres)
		s.Password = password
		s.SSLMode = "require"

		cfg, err := pgx.ParseConfig(s.DSN())

		suite.Require().NoError(err, password)
		suite.Equal(password, cfg.Password, password)
		suite.NotNil(cfg.TLSConfig, "%q must not change the sslmode", password)
	}
}

func (suite *dsnTestSuite) TestPostgresDSNWithoutOptionalValues() {
	s := settings(Postgres)
	s.Password, s.SSLMode = "", ""

	dsn := s.DSN()

	suite.NotContains(dsn, "password=")
	suite.NotContains(dsn, "sslmode=", "an empty sslmode would take the next setting as its value")
	cfg, err := pgx.ParseConfig(dsn)
	suite.Require().NoError(err)
	suite.Equal("utc", cfg.RuntimeParams["timezone"])
}

func (suite *dsnTestSuite) TestMysqlDSN() {
	for _, dbType := range []string{Mysql, MariaDB} {
		s := settings(dbType)
		s.Port = "3306"

		suite.Equal("root:secret@tcp(localhost:3306)/shipwave?parseTime=true&timeout=5s", s.DSN(), dbType)
	}
}

func (suite *dsnTestSuite) TestMysqlDSNParses() {
	s := settings(Mysql)
	s.Password = "p@ss/w:rd"

	cfg, err := mysql.ParseDSN(s.DSN())

	suite.Require().NoError(err)
	suite.Equal("p@ss/w:rd", cfg.Passwd)
	suite.Equal("localhost:5432", cfg.Addr)
	suite.Equal("shipwave", cfg.DBName)
	suite.True(cfg.ParseTime)
	suite.Equal(time.UTC, cfg.Loc)
	suite.Equal(ConnectTimeout, cfg.Timeout)
	suite.False(cfg.MultiStatements, "only the migrations run many statements at once")
}

func (suite *dsnTestSuite) TestIPv6Host() {
	s := settings(Mysql)
	s.Host = "::1"

	suite.Contains(s.DSN(), "tcp([::1]:5432)")
	s.Type = Postgres
	suite.Contains(s.MigrateURL(), "@[::1]:5432/shipwave?")
}

func (suite *dsnTestSuite) TestPostgresMigrateURL() {
	s := settings(Postgres)
	s.Password = "p@ss w/rd"

	u, err := url.Parse(s.MigrateURL())

	suite.Require().NoError(err)
	suite.Equal("postgres", u.Scheme)
	suite.Equal("localhost:5432", u.Host)
	suite.Equal("/shipwave", u.Path)
	suite.Equal("root", u.User.Username())
	password, _ := u.User.Password()
	suite.Equal("p@ss w/rd", password)
	suite.Equal(url.Values{"sslmode": {"disable"}, "timezone": {"utc"}, "connect_timeout": {"5"}}, u.Query())
}

func (suite *dsnTestSuite) TestPostgresMigrateURLWithoutOptionalValues() {
	s := settings(Postgres)
	s.Password, s.SSLMode = "", ""

	migrateURL := s.MigrateURL()

	suite.Contains(migrateURL, "postgres://root@localhost:5432/shipwave?")
	suite.NotContains(migrateURL, "sslmode")
}

func (suite *dsnTestSuite) TestMysqlMigrateURL() {
	s := settings(Mysql)
	s.Port = "3306"

	suite.Equal("mysql://root:secret@tcp(localhost:3306)/shipwave?parseTime=true&timeout=5s", s.MigrateURL())
}

func (suite *dsnTestSuite) TestUnsupportedType() {
	for _, dbType := range []string{"", "sqlite"} {
		suite.Empty(settings(dbType).DSN(), dbType)
		suite.Empty(settings(dbType).MigrateURL(), dbType)
	}
}
