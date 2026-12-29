# Semgrep with a fixed set of rules. It runs with no network.
FROM semgrep/semgrep@sha256:2408c330d17e5454690bb878ecbe48161ca20dca131c763128f0dc4b01e27d40
# Git checks the content against the commit's hash.
RUN git init --quiet /tmp/r && cd /tmp/r \
 && git fetch --quiet --depth 1 https://github.com/semgrep/semgrep-rules bcee624f7732fd29d7fea9a3256a4aa9d3a9bbe3 \
 && git checkout --quiet FETCH_HEAD \
 && mkdir /rules && cp LICENSE /rules/ \
 && for d in go html javascript typescript dockerfile/security generic/html-templates generic/nginx generic/unicode problem-based-packs/insecure-transport/go-stdlib; do \
      find "$d" -type f \( -name '*.yaml' -o -name '*.yml' \) ! -name '*.test.*' -exec cp --parents {} /rules/ \; ; done \
 && rm -rf /tmp/r
ENV HOME=/tmp \
    SEMGREP_SEND_METRICS=off \
    SEMGREP_ENABLE_VERSION_CHECK=0
WORKDIR /work
