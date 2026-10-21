ARG RUNTIME_BASE=mcr.microsoft.com/dotnet/runtime-deps:10.0
FROM ${RUNTIME_BASE}

ARG APP_VERSION=unknown
LABEL org.opencontainers.image.title="MoShiro Agent" \
      org.opencontainers.image.description="MoShiro Agent for Linux: listens and dials" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.version="$APP_VERSION"

COPY --chown=1654:1654 app/ /usr/local/bin/
COPY --chown=1654:1654 config/ /etc/moshiro/
COPY --chown=1654:1654 --chmod=0755 entrypoint.sh /usr/local/bin/moshiro-entrypoint

ENV LD_LIBRARY_PATH=/usr/local/bin
USER 1654:1654
WORKDIR /etc/moshiro
VOLUME ["/etc/moshiro"]
ENTRYPOINT ["/usr/local/bin/moshiro-entrypoint"]
