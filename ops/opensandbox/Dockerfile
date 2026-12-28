# The machine that agents work in on OpenSandbox. See README.md.
FROM node:22-bookworm-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends bash ca-certificates curl git tar \
    && rm -rf /var/lib/apt/lists/*

# The version that Still expects: piPackage in server/internal/agents/runner/pi.go.
# Another one is not used, and Still installs its own in every session.
RUN npm install -g --ignore-scripts --no-audit --no-fund @earendil-works/pi-coding-agent@1.11.0 \
    && test "$(pi --version)" = 1.11.0

# Only for agents that use Claude Code, such as --build-arg CLAUDE_CODE_VERSION=2.1.358
ARG CLAUDE_CODE_VERSION=
RUN if [ -n "$CLAUDE_CODE_VERSION" ]; then \
        npm install -g --no-audit --no-fund "@anthropic-ai/claude-code@$CLAUDE_CODE_VERSION" && claude --version; \
    fi

WORKDIR /tmp
