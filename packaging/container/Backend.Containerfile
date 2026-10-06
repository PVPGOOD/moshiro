FROM mcr.microsoft.com/dotnet/runtime-deps:10.0-alpine

ARG APP_VERSION=unknown
LABEL org.opencontainers.image.title="Monitor Backend" \
      org.opencontainers.image.description="Self-hosted network path quality monitoring backend" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.version="$APP_VERSION"

WORKDIR /app
COPY --chown=1654:1654 app/monitor-backend /app/monitor-backend
COPY --chown=1654:1654 data/.keep /data/.keep

ENV ASPNETCORE_HTTP_PORTS=8080 \
    Monitor__DataDirectory=/data \
    DOTNET_EnableDiagnostics=0

USER 1654:1654
VOLUME ["/data"]
EXPOSE 8080
ENTRYPOINT ["/app/monitor-backend"]
