# Runs the project's tests and the tools that judge its code. No agent opens a session here.
FROM golang:1.27-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS tools
# go install checks every module against the public checksum database.
RUN CGO_ENABLED=0 GOBIN=/tools go install github.com/zricethezav/gitleaks/v8@v8.30.1 \
 && CGO_ENABLED=0 GOBIN=/tools go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 \
 && CGO_ENABLED=0 GOBIN=/tools go install golang.org/x/vuln/cmd/govulncheck@v1.11.0

FROM golang:1.27-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e
COPY --from=tools /tools/ /usr/local/bin/
COPY warm /warm
ENV HOME=/tmp \
    GOCACHE=/cache \
    GOTOOLCHAIN=local \
    GOPROXY=off
# The standard library comes compiled in the image. A cache kept between runs
# would be faster, but the code under test could write to it and change the
# result of a later run.
RUN mkdir /warm/src && mv /warm/go.mod.txt /warm/src/go.mod && mv /warm/warm_test.go.txt /warm/src/warm_test.go \
 && go build std && cd /warm/src && go test ./... && chmod -R a+rwX /cache
RUN install -d -m 0777 /work
WORKDIR /work
