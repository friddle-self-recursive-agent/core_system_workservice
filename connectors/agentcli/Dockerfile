ARG BASE_IMAGE=node:22-bookworm-slim
FROM ${BASE_IMAGE}
ARG OPENCODE_VERSION=1.19.6
ARG PI_VERSION=1.10.0
ARG CLAUDE_VERSION=2.1.347
ARG CODEX_VERSION=0.177.1
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates git \
    && rm -rf /var/lib/apt/lists/* \
    && npm install --global "opencode-ai@${OPENCODE_VERSION}" \
    && npm install --global --ignore-scripts "@earendil-works/pi-coding-agent@${PI_VERSION}" \
    && npm cache clean --force
RUN npm install --global "@anthropic-ai/claude-code@${CLAUDE_VERSION}" "@openai/codex@${CODEX_VERSION}" \
    && npm cache clean --force
COPY session.mjs models.mjs codex_settings.mjs /opt/connectops-agent/
USER node
