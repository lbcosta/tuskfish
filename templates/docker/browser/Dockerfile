# Runs Claude Code next to a real browser. The meter uses it to follow the
# hidden script on a saved version of the app.
FROM node:22-bookworm@sha256:9e8b1147e80ab337b0f2f41bfac690fea276ca07260da6131096cee403152d63 AS cli
RUN npm install -g @anthropic-ai/claude-code@2.1.358 \
 && cp "$(readlink -f /usr/local/bin/claude)" /claude \
 && npm install --prefix /browser playwright@1.56.1

FROM mcr.microsoft.com/playwright:v1.56.1-noble@sha256:f1e7e01021efd65dd1a2c56064be399f3e4de00fd021ac561325f2bfbb2b837a
COPY --from=cli /claude /usr/local/bin/claude
COPY --from=cli /browser/node_modules /node_modules
RUN install -d -m 0777 /work /home/agent
ENV HOME=/home/agent \
    CLAUDE_CONFIG_DIR=/home/agent/.claude \
    DISABLE_AUTOUPDATER=1 \
    CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 \
    CLAUDE_CODE_DISABLE_MODEL_ACCESS_FALLBACK=1
WORKDIR /work
