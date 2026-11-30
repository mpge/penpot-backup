ARG PG_MAJOR=15
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -mod=vendor -trimpath -ldflags="-s -w" -o /penpot-backup ./cmd/penpot-backup

# The PostgreSQL image has the pg_dump that matches the server.
FROM postgres:${PG_MAJOR}-alpine
RUN apk add --no-cache ca-certificates git openssh-client tzdata \
    && adduser -D -u 10001 app \
    && install -d -o app -g app /data
COPY --from=build /penpot-backup /usr/local/bin/penpot-backup
USER app
ENV DATA_DIR=/data HOME=/tmp
VOLUME /data
EXPOSE 8090
STOPSIGNAL SIGTERM
ENTRYPOINT ["penpot-backup"]
CMD ["serve"]
