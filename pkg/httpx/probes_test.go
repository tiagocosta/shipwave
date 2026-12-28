package httpx

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/suite"
)

type probesTestSuite struct {
	suite.Suite
}

func TestProbesTestSuite(t *testing.T) {
	suite.Run(t, new(probesTestSuite))
}

func (suite *probesTestSuite) Test_GivenTheProbes_WhenIsProbe_ThenTrue() {
	for _, path := range []string{LivenessPath, ReadinessPath, ReadinessPath + "?verbose=1"} {
		suite.True(IsProbe(httptest.NewRequest(http.MethodGet, path, nil)), path)
	}
}

func (suite *probesTestSuite) Test_GivenAPathThatStartsLikeAProbe_WhenIsProbe_ThenFalse() {
	for _, path := range []string{"/livezz", "/readyz/db", "/api/v1/readyz", "/health", "/"} {
		suite.False(IsProbe(httptest.NewRequest(http.MethodGet, path, nil)), path)
	}
}
