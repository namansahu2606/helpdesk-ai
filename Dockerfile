# ---- build stage: compile every command into static binaries
FROM golang:1.27-alpine AS builder
WORKDIR /src
# Dependencies first, as their own layer: rebuilds after a code change
# reuse the download.
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# CGO_ENABLED=0: static binaries that need no C libraries in the run stage.
# -trimpath and -s -w: no local paths or debug symbols in the binaries.
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/...

# ---- run stage: no compiler and no source code, just the binaries
FROM alpine:3.22
# ca-certificates: HTTPS to hosted LLM APIs. The app user: never run as root.
RUN apk add --no-cache ca-certificates && adduser -D -u 10001 app
COPY --from=builder /out/ /usr/local/bin/
USER app
ENV APP_ENV=production
EXPOSE 8080
# seed, createadmin and triage are in the image too:
#   docker compose exec api seed
ENTRYPOINT ["api"]
