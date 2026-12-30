# Runs Claude Code and, for the Builder, the Go tool chain.
# Images are pinned by digest: the tool must not change in the middle of a comparison.
FROM node:22-bookworm@sha256:9e8b1147e80ab337b0f2f41bfac690fea276ca07260da6131096cee403152d63 AS cli
# npm checks the package against the registry's integrity hash.
RUN npm install -g @anthropic-ai/claude-code@2.1.358 \
 && cp "$(readlink -f /usr/local/bin/claude)" /claude

FROM golang:1.27-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e
COPY --from=cli /claude /usr/local/bin/claude
COPY warm /warm
RUN install -d -m 0777 /work /home/agent
ENV HOME=/home/agent \
    CLAUDE_CONFIG_DIR=/home/agent/.claude \
    DISABLE_AUTOUPDATER=1 \
    CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 \
    CLAUDE_CODE_DISABLE_MODEL_ACCESS_FALLBACK=1 \
    GOCACHE=/cache \
    GOTOOLCHAIN=local \
    GOPROXY=off
# The standard library comes compiled in the image, so the first Go command of
# a session does not wait for it. The cache is not kept between sessions: an
# agent could change it, and with it the result of a later one.
RUN mkdir /warm/src && mv /warm/go.mod.txt /warm/src/go.mod && mv /warm/warm_test.go.txt /warm/src/warm_test.go \
 && go build std && cd /warm/src && go test ./... && chmod -R a+rwX /cache
WORKDIR /work
