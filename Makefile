# MODERNIZE is the analyzer behind gopls's "modernize" hints, such as fmt.Appendf
# for []byte(fmt.Sprintf(...)). Keep it in step with modernize in cli/e2e.
MODERNIZE := golang.org/x/tools/go/analysis/passes/modernize/cmd/modernize@v0.53.0

## test: runs all tests
test:
	@go test -v ./...

## lint: checks the formatting (gofmt), then runs go vet and modernize, the end-to-end tests included; the templates are checked by test_e2e, in the projects it generates
lint:
	@test -z "$$(gofmt -l .)" || { echo "not gofmt-formatted:"; gofmt -l .; exit 1; }
	@go vet ./...
	@go vet -tags e2e ./cli/e2e/
	@go run $(MODERNIZE) ./...
	@GOFLAGS=-tags=e2e go run $(MODERNIZE) ./cli/e2e/
	@echo "lint ok"

# E2E_TIMEOUT bounds the end-to-end tests: raise it on a slower machine, such as
# a runner of the CI.
E2E_TIMEOUT ?= 15m

## test_e2e: generates projects with the real CLI and builds, vets, tests and gofmt-checks them (slow)
test_e2e:
	@go test -tags e2e -count=1 -timeout $(E2E_TIMEOUT) -v ./cli/e2e/

## cover: opens coverage in browser
cover:
	@go test -coverprofile=coverage.out ./... && go tool cover -html=coverage.out

## coverage: displays test coverage
coverage:
	@go test -cover ./...

## build_cli: builds the command line tool into bin/shipwave, to try it without installing it
build_cli:
	@go build -o bin/shipwave .
	@echo "built $(CURDIR)/bin/shipwave"

## install_cli: builds the command line tool and installs it as ~/go/bin/shipwave
install_cli:
	@go build -o ~/go/bin/shipwave -ldflags '-s -w' .
