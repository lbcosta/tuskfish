# Runs Gemini through the Antigravity CLI. It has no Claude login and no compiler.
FROM buildpack-deps:bookworm-curl@sha256:cd11f7acb225fde8cc209fcd43d870a61a0a77cddaa7928c7f8a849ebf1c6387
# The installer offers no fixed version. `tuskfish doctor` shows the one installed.
RUN install -d /opt/agy \
 && curl -fsSL https://antigravity.google/cli/install.sh -o /tmp/install.sh \
 && HOME=/opt/agy bash /tmp/install.sh \
 && chmod -R a+rX /opt/agy \
 && install -d -m 0777 /work /home/agent
ENV PATH=/opt/agy/.local/bin:$PATH \
    HOME=/home/agent \
    AGY_CLI_DISABLE_AUTO_UPDATE=true
WORKDIR /work
