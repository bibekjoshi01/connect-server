# syntax=docker/dockerfile:1

# Compile both executables with the toolchain required by go.mod.
FROM golang:1.26.11-bookworm AS build
WORKDIR /connect
ENV CGO_ENABLED=0 GOTOOLCHAIN=local

# Download dependencies separately so source edits can reuse this layer.
COPY go.mod go.sum ./
RUN go mod download

# These directories include the embedded SQL, API specs and Swagger assets.
COPY src/ ./src/
COPY contracts/ ./contracts/
RUN go build -trimpath -o /out/connect-api ./src/api \
    && go build -trimpath -o /out/connect-migrate ./src/migrate

# Run the compiled application without the Go toolchain or a shell.
FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/ /app/
WORKDIR /app
USER 65532:65532
EXPOSE 8080
CMD ["/app/connect-api"]
