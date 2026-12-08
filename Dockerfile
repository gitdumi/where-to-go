# Builds a small image for the Raspberry Pi (linux/arm64) or any other platform.
# The CSS and JS are committed and embedded, so no Node step is needed.
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/where-to-go ./cmd/where-to-go

FROM alpine:3.22
# ca-certificates for scraping HTTPS sites; wget (busybox) is used by the healthcheck.
RUN apk add --no-cache ca-certificates tzdata \
 && adduser -D -u 1000 app \
 && mkdir /data && chown app:app /data
COPY --from=build /out/where-to-go /usr/local/bin/where-to-go
# The repo's config is the default. The container always listens on 8080 (the
# healthcheck and port mappings expect it) and keeps its database in /data.
COPY config.yaml /app/config.yaml
RUN sed -i -e 's|^listen:.*|listen: ":8080"|' -e 's|^db_path:.*|db_path: "/data/events.db"|' /app/config.yaml
USER app
WORKDIR /app
ENV TZ=Europe/Bucharest
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=1m --timeout=5s --start-period=20s \
  CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["where-to-go"]
CMD ["-config", "/app/config.yaml"]
