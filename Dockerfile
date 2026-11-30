# To back up another major version, build with
# --build-arg POSTGRES_IMAGE=postgres:16-alpine
ARG POSTGRES_IMAGE=postgres:15-alpine@sha256:71280c83ff4f237f613c69f706729310e1ab65f70f6c06824bc53ba6b7480875
FROM golang:1.27-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -mod=vendor -trimpath -ldflags="-s -w" -o /penpot-backup ./cmd/penpot-backup

# The PostgreSQL image has the pg_dump that matches the server.
FROM ${POSTGRES_IMAGE}
RUN apk upgrade --no-cache \
    && rm -f /usr/local/bin/gosu \
    && apk add --no-cache ca-certificates git openssh-client tzdata \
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
