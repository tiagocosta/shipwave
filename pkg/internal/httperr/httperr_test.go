package httperr

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type httperrTestSuite struct {
	suite.Suite
}

func TestHttperrTestSuite(t *testing.T) {
	suite.Run(t, new(httperrTestSuite))
}

// lateContext is a context past its deadline that has not ended yet, as the
// transport may see it when the Timeout of the http.Client fires.
type lateContext struct{ context.Context }

func (lateContext) Deadline() (time.Time, bool) { return time.Now().Add(-time.Millisecond), true }

func (suite *httperrTestSuite) Test_GivenAFailure_WhenKind_ThenItIsItsKind() {
	background := context.Background()
	canceled, cancel := context.WithCancel(background)
	cancel()
	requestCanceled := errors.New("net/http: request canceled")
	refused := &net.OpError{Op: "dial", Err: errors.New("connection refused")}

	for name, tc := range map[string]struct {
		ctx  context.Context
		err  error
		want string
	}{
		"deadline":                       {background, fmt.Errorf("get: %w", context.DeadlineExceeded), Timeout},
		"network timeout":                {background, &net.OpError{Op: "read", Err: os.ErrDeadlineExceeded}, Timeout},
		"timeout of the client":          {lateContext{background}, requestCanceled, Timeout},
		"timeout of the client, dialing": {lateContext{background}, context.Canceled, Timeout},
		"canceled by the caller":         {canceled, requestCanceled, Canceled},
		"canceled":                       {background, context.Canceled, Canceled},
		"refused":                        {background, refused, Network},
		"connection closed":              {background, io.EOF, Network},
		"body cut":                       {background, io.ErrUnexpectedEOF, Network},
		"another":                        {background, errors.New("malformed HTTP response"), Other},
	} {
		suite.Equal(tc.want, Kind(tc.ctx, tc.err), name)
	}
}
