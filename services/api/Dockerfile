ARG GO_IMAGE=golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280
ARG RUNTIME_IMAGE=alpine:3.23@sha256:469c9ea410b9215eaee7976ba6c0639039b444be8e5d638f7abbada189971eb2
FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/anm-api ./cmd/anm-api

FROM postgres:17-alpine@sha256:f9cf3e1f0066f0eb0c48707d864f0ac5941e9ff454a072077d97a4d278d07d73 AS maintenance
RUN apk add --no-cache gnupg \
    && addgroup -g 65532 maintenance \
    && adduser -D -H -u 65532 -G maintenance maintenance \
    && mkdir /backups && chown maintenance:maintenance /backups
COPY --from=build /out/anm-api /usr/local/bin/anm-api
USER 65532:65532

FROM ${RUNTIME_IMAGE}
COPY --from=build /out/anm-api /usr/local/bin/anm-api
ENV GIN_MODE=release ANM_LISTEN=:8080
USER 65532:65532
ENTRYPOINT ["anm-api"]
CMD ["serve"]
