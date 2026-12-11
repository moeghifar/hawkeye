# Hardened image for hawkeye. Build: docker build --build-arg APP_VERSION=$(git describe --tags --always) -t hawkeye .
# Base images are pinned by digest; bump them deliberately (Dependabot watches them).
FROM cgr.dev/chainguard/go:latest@sha256:3995eafeb45a378b274a6ef9821751f1059f1b2d09666b7ad9f3a1f7b54671d2 AS builder

WORKDIR /workdir

COPY go.mod go.sum ./
RUN go mod download && go mod verify

COPY . .
ARG APP_VERSION=dev
# libgo_envy_slim drops .env/godotenv support: in a container the environment
# is supplied by the orchestrator, and reading a stray .env would be a surprise.
RUN CGO_ENABLED=0 go build -trimpath -buildvcs=false -tags libgo_envy_slim \
	-ldflags="-s -w -X main.AppVersion=${APP_VERSION}" -o /app .

# --- Runtime: no shell, no package manager, only the static binary ---
FROM cgr.dev/chainguard/static:latest@sha256:9616212efb30553fb3426d2ce6dc82ff0c0199b209052683a76401331b654b80

COPY --from=builder /app /app

# Numeric so Kubernetes runAsNonRoot can verify it.
USER 65532:65532

ENV APP_ENV=production APP_PORT=8080

# Only meaningful for SASN_STORAGE_TYPE=local; an s3 deployment never writes here.
VOLUME ["/storage"]
EXPOSE 8080

# No shell or curl here to run a probe; probe from the orchestrator.
HEALTHCHECK NONE

# Secrets (DB DSN, S3 keys) must come from the runtime, never the image.
ENTRYPOINT ["/app"]
CMD ["serve"]
