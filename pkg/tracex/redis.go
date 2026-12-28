package tracex

import (
	"slices"
	"strings"

	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel/trace"
)

// Redis makes a span of each command of rdb ("get", "evalsha", or
// "redis.pipeline get set"), a child of the span of the command's ctx
// (ChildOnly): the commands made outside a request are not traced. The span
// has the command's name, never its arguments, which are the keys and the
// cached values. A miss (redis.Nil) is not an error. The commands that set up
// a new connection (hello, auth, client setinfo, select) are not traced:
// they are not the app's work.
func Redis(rdb *redis.Client, provider trace.TracerProvider) error {
	return redisotel.InstrumentTracing(rdb,
		redisotel.WithTracerProvider(ChildOnly(provider)),
		redisotel.WithDBStatement(false),
		redisotel.WithCallerEnabled(false),
		redisotel.WithCommandFilter(setupCommand),
		redisotel.WithCommandsFilter(func(cmds []redis.Cmder) bool { return !slices.ContainsFunc(cmds, notSetup) }),
	)
}

// setupCommand tells the commands go-redis sends on a new connection. auth
// and hello are not sent through the hooks today; they are here, as in
// redisotel's default filter, in case they are.
func setupCommand(cmd redis.Cmder) bool {
	switch strings.ToLower(cmd.Name()) {
	case "hello", "auth", "client", "select", "readonly":
		return true
	}
	return false
}

func notSetup(cmd redis.Cmder) bool { return !setupCommand(cmd) }
