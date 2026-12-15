# Keep the builder in sync with the go.mod toolchain (ISS-116).
FROM golang:1.26.12@sha256:5f240956f965ebed294243ca174e775f8357e25d3a7bce8923d69c0909b08f7f AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -ldflags="-s -w -X main.version=${VERSION}" -o /out/auto-agent ./cmd/auto-agent

# Runtime stage: distroless, no shell, runs as uid 65532 (ISS-010).
# /var/log/auto-agent is a mounted volume, never the image filesystem.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/auto-agent /auto-agent
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/auto-agent"]
