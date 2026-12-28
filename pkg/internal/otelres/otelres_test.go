package otelres

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/suite"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
)

type otelresTestSuite struct {
	suite.Suite
}

func TestOtelresTestSuite(t *testing.T) {
	suite.Run(t, new(otelresTestSuite))
}

func (suite *otelresTestSuite) SetupTest() {
	suite.T().Setenv("OTEL_RESOURCE_ATTRIBUTES", "")
	suite.T().Cleanup(func() { hostname = defaultHostname })
}

var defaultHostname = hostname

func (suite *otelresTestSuite) value(res *resource.Resource, key string) (string, bool) {
	v, ok := res.Set().Value(attributeKey(key))
	return v.AsString(), ok
}

func (suite *otelresTestSuite) Test_GivenAHostName_WhenService_ThenItIsTheInstanceIdBesideTheNameAndVersion() {
	hostname = func() (string, error) { return "shop-7d9f-abcde", nil }

	res, err := Service("shop", "v1.2.3")

	suite.Require().NoError(err)
	id, _ := suite.value(res, "service.instance.id")
	suite.Equal("shop-7d9f-abcde", id)
	name, _ := suite.value(res, "service.name")
	suite.Equal("shop", name)
	version, _ := suite.value(res, "service.version")
	suite.Equal("v1.2.3", version)
}

func (suite *otelresTestSuite) Test_GivenNoVersion_WhenService_ThenItLeavesTheVersionOut() {
	res, err := Service("shop", "")

	suite.Require().NoError(err)
	_, ok := suite.value(res, "service.version")
	suite.False(ok)
}

func (suite *otelresTestSuite) Test_GivenNoHostName_WhenService_ThenEachProcessHasARandomInstanceId() {
	for name, h := range map[string]func() (string, error){
		"an error":   func() (string, error) { return "", errors.New("no host name") },
		"empty name": func() (string, error) { return "", nil },
	} {
		hostname = h

		first, err := Service("shop", "")
		suite.Require().NoError(err)
		second, err := Service("shop", "")
		suite.Require().NoError(err)

		a, _ := suite.value(first, "service.instance.id")
		b, _ := suite.value(second, "service.instance.id")
		suite.Len(a, 16, name)
		suite.NotEqual(a, b, name)
	}
}

func (suite *otelresTestSuite) Test_GivenOtelResourceAttributes_WhenService_ThenTheyOverrideTheInstanceIdButNotTheName() {
	hostname = func() (string, error) { return "host", nil }
	suite.T().Setenv("OTEL_RESOURCE_ATTRIBUTES", "service.instance.id=pod-1,service.name=other,deployment.environment.name=prod")

	res, err := Service("shop", "")

	suite.Require().NoError(err)
	id, _ := suite.value(res, "service.instance.id")
	suite.Equal("pod-1", id)
	name, _ := suite.value(res, "service.name")
	suite.Equal("shop", name)
	env, _ := suite.value(res, "deployment.environment.name")
	suite.Equal("prod", env)
}

func attributeKey(key string) attribute.Key { return attribute.Key(key) }

func (suite *otelresTestSuite) Test_GivenMalformedOtelResourceAttributes_WhenService_ThenItKeepsTheRestAndTheInstanceId() {
	hostname = func() (string, error) { return "host", nil }
	suite.T().Setenv("OTEL_RESOURCE_ATTRIBUTES", "team=core,broken")

	res, err := Service("shop", "")

	suite.Require().NoError(err)
	id, _ := suite.value(res, "service.instance.id")
	suite.Equal("host", id)
	team, _ := suite.value(res, "team")
	suite.Equal("core", team)
}
