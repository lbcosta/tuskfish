# The same targets run locally and in CI. `make check` is the whole pipeline.
TOOLS := $(CURDIR)/.tools
export GOTOOLCHAIN := local

GITLEAKS    := github.com/zricethezav/gitleaks/v8@v8.30.1
GOLANGCI    := github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.11.0

.PHONY: check tools secrets format lint vuln test build

check: tools secrets format lint vuln test build

# go install checks every module against the public checksum database.
tools:
	GOBIN=$(TOOLS) go install $(GITLEAKS)
	GOBIN=$(TOOLS) go install $(GOLANGCI)
	GOBIN=$(TOOLS) go install $(GOVULNCHECK)

# Whole history first, then files not committed yet. --redact keeps the secret itself out of public logs.
secrets:
	$(TOOLS)/gitleaks git --redact --no-banner .
	git ls-files -co --exclude-standard -z | xargs -0 cat | $(TOOLS)/gitleaks stdin --redact --no-banner

format:
	@out="$$(gofmt -l .)"; test -z "$$out" || { echo "gofmt needed: $$out"; exit 1; }
	go mod tidy -diff

lint:
	$(TOOLS)/golangci-lint run ./...

vuln:
	$(TOOLS)/govulncheck ./...

test:
	go test -race ./...

build:
	go build ./...
