# Build. CGO stays off: every dependency is pure Go, so the binary is static and
# the runtime image needs no libc beyond what distroless provides.
FROM golang:1.26-alpine AS build

WORKDIR /src

# Dependencies first, so a source-only change does not re-download the module
# cache.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# libgo_envy_slim drops .env/godotenv support: in a container the environment
# is supplied by the orchestrator, and reading a stray .env would be a surprise.
ARG VERSION=dev
RUN CGO_ENABLED=0 go build \
	-tags libgo_envy_slim \
	-ldflags "-s -w -X main.AppVersion=${VERSION}" \
	-o /out/hawkeye .

FROM gcr.io/distroless/static-debian12:nonroot

WORKDIR /app
COPY --from=build /out/hawkeye /app/hawkeye

# Only meaningful for SASN_STORAGE_TYPE=local; an s3 deployment never writes here.
VOLUME ["/app/storage"]
EXPOSE 8080

USER nonroot:nonroot
ENTRYPOINT ["/app/hawkeye"]
CMD ["serve"]
