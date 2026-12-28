package requestid

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
)

type requestIDTestSuite struct {
	suite.Suite
}

func TestRequestIDTestSuite(t *testing.T) {
	suite.Run(t, new(requestIDTestSuite))
}

func (suite *requestIDTestSuite) Test_GivenNew_WhenCalledTwice_ThenTwoDifferentHexIds() {
	a, b := New(), New()

	suite.Len(a, 32)
	suite.NotEqual(a, b)
	suite.Regexp(`^[0-9a-f]{32}$`, a)
	_, ok := Parse(a)
	suite.True(ok, "a new id is a valid one")
}

func (suite *requestIDTestSuite) Test_GivenValidIds_WhenParse_ThenKept() {
	for _, id := range []string{
		"a",
		"6f1c2a4e-1b7d-4c8e-9f0a-2b3c4d5e6f70",
		"Root_1.5e8:abc",
		"ABCxyz-019",
		strings.Repeat("x", MaxLength),
	} {
		got, ok := Parse(id)

		suite.True(ok, id)
		suite.Equal(id, got)
	}
}

func (suite *requestIDTestSuite) Test_GivenInvalidIds_WhenParse_ThenRefused() {
	for _, id := range []string{
		"",
		strings.Repeat("x", MaxLength+1),
		"has space",
		`quote"`,
		"new\nline",
		"semi;colon",
		"slash/",
		"çá",
		"a=b",
		"{}",
	} {
		got, ok := Parse(id)

		suite.False(ok, "%q", id)
		suite.Empty(got)
	}
}

func (suite *requestIDTestSuite) Test_GivenAContextWithAnId_WhenFrom_ThenTheId() {
	ctx := With(context.Background(), "abc")

	id, ok := From(ctx)

	suite.True(ok)
	suite.Equal("abc", id)
}

func (suite *requestIDTestSuite) Test_GivenAContextWithoutAnId_WhenFrom_ThenNone() {
	for _, ctx := range []context.Context{context.Background(), With(context.Background(), "")} {
		id, ok := From(ctx)

		suite.False(ok)
		suite.Empty(id)
	}
}
