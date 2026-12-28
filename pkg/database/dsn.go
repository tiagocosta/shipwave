package database

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
)

const (
	// Timezone is the session time zone of the connections: times are stored
	// and read in UTC.
	Timezone = "utc"
	// ConnectTimeout is how long opening a connection may take.
	ConnectTimeout = 5 * time.Second
)

// Settings are the connection settings of a database, as in .env
// (DATABASE_TYPE, DATABASE_HOST, ...).
type Settings struct {
	// Type is Postgres, Mysql or MariaDB.
	Type     string
	Host     string
	Port     string
	User     string
	Password string
	Name     string
	// SSLMode is the sslmode of Postgres, such as disable or verify-full;
	// empty uses the driver's default. MySQL and MariaDB ignore it.
	SSLMode string
	// Pool is the pool of connections OpenDB opens.
	Pool Pool
}

// DSN returns the data source name OpenDB takes, or "" for an unsupported
// type. Its values may have any character, such as a password with spaces or
// quotes.
func (s Settings) DSN() string {
	switch s.Type {
	case Postgres:
		pairs := []string{
			"host=" + quoteValue(s.Host),
			"port=" + quoteValue(s.Port),
			"user=" + quoteValue(s.User),
			"dbname=" + quoteValue(s.Name),
		}
		if s.SSLMode != "" {
			pairs = append(pairs, "sslmode="+quoteValue(s.SSLMode))
		}
		pairs = append(pairs,
			"timezone="+Timezone,
			"connect_timeout="+strconv.Itoa(int(ConnectTimeout.Seconds())),
		)
		if s.Password != "" {
			pairs = append(pairs, "password="+quoteValue(s.Password))
		}
		return strings.Join(pairs, " ")

	case Mysql, MariaDB:
		return s.mysqlConfig().FormatDSN()

	default:
		return ""
	}
}

// MigrateURL returns the URL golang-migrate takes, or "" for an unsupported type.
func (s Settings) MigrateURL() string {
	switch s.Type {
	case Postgres:
		u := &url.URL{
			Scheme: "postgres",
			Host:   net.JoinHostPort(s.Host, s.Port),
			Path:   s.Name,
		}
		if s.Password != "" {
			u.User = url.UserPassword(s.User, s.Password)
		} else {
			u.User = url.User(s.User)
		}

		q := u.Query()
		if s.SSLMode != "" {
			q.Set("sslmode", s.SSLMode)
		}
		q.Set("timezone", Timezone)
		q.Set("connect_timeout", strconv.Itoa(int(ConnectTimeout.Seconds())))
		u.RawQuery = q.Encode()
		return u.String()

	case Mysql, MariaDB:
		// golang-migrate's mysql driver takes the mysql:// prefix followed by a
		// go-sql-driver DSN, and runs a file of many statements on its own
		// (it sets multiStatements)
		cfg := s.mysqlConfig()
		return "mysql://" + cfg.FormatDSN()

	default:
		return ""
	}
}

func (s Settings) mysqlConfig() *mysql.Config {
	cfg := mysql.NewConfig()
	cfg.User = s.User
	cfg.Passwd = s.Password
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(s.Host, s.Port)
	cfg.DBName = s.Name
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	cfg.Timeout = ConnectTimeout
	return cfg
}

// quoteValue quotes a value of a Postgres keyword/value connection string,
// escaping its quotes and backslashes, so a space or a quote in it cannot end
// it early or add another setting.
func quoteValue(value string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(value)
	return fmt.Sprintf("'%s'", escaped)
}
