# syntax=docker/dockerfile:1.7

FROM ubuntu:26.04@sha256:d66b366dac61b575bee2aef07e9c26e8070096fbe84a3d4d3eb0da069b5d76db

ARG OPENCODE_VERSION=2.4.3
ARG OPENCODE_SHA256=1bf509e8055b00693bf14d1623fd74712a7c6c107565e2acf38044944e7535d7

RUN apt-get update && \
    DEBIAN_FRONTEND=noninteractive apt-get install --no-install-recommends -y \
        bash \
        build-essential \
        ca-certificates \
        curl \
        git \
        jq \
        python3 \
        python3-venv \
        ripgrep && \
    rm -rf /var/lib/apt/lists/*

RUN curl --fail --silent --show-error --location \
        --proto '=https' --tlsv1.2 \
        "https://github.com/anomalyco/opencode/releases/download/v${OPENCODE_VERSION}/opencode-linux-x64.tar.gz" \
        --output /tmp/opencode.tar.gz && \
    echo "${OPENCODE_SHA256}  /tmp/opencode.tar.gz" | sha256sum --check --strict && \
    tar -xzf /tmp/opencode.tar.gz -C /usr/local/bin opencode && \
    rm /tmp/opencode.tar.gz && \
    opencode --version

COPY opencode.json /etc/opencode/opencode.json
COPY classification-answer.py classification-correction.py /usr/local/bin/
COPY opencode-entrypoint.sh /usr/local/bin/snapforge-opencode
RUN chmod 0755 /usr/local/bin/snapforge-opencode && \
    install -d -m 0755 /run/agent-credentials && \
    rm -rf /tmp/opencode && \
    install -d -m 0700 -o 1000 -g 1000 /tmp/opencode

USER 1000:1000
ENV HOME=/tmp/opencode/home \
    XDG_CONFIG_HOME=/tmp/opencode/config \
    XDG_DATA_HOME=/tmp/opencode/data \
    XDG_CACHE_HOME=/tmp/opencode/cache \
    XDG_STATE_HOME=/tmp/opencode/state \
    OPENCODE_DB=:memory:
WORKDIR /workspace
CMD ["/usr/local/bin/snapforge-opencode"]
