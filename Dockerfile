# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine3.24 AS build
ARG TARGETOS
ARG TARGETARCH
# .git is not in the build context; CI passes git describe output.
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X github.com/pflege-de-labs/okf-mcp/internal/cli.Version=${VERSION}" -o /out/okf-mcp ./cmd/okf-mcp

# alpine instead of distroless: the crossplane tool-pack shells out to git
FROM alpine:3.24
RUN apk add --no-cache git ca-certificates \
    && mkdir -p /cache \
    && chown 65532:65532 /cache
COPY --from=build /out/okf-mcp /usr/local/bin/okf-mcp
USER 65532:65532
ENV HOME=/tmp
EXPOSE 8000
ENTRYPOINT ["/usr/local/bin/okf-mcp"]
CMD ["serve", "--transport=http", "--addr=:8000", "--cache-dir=/cache"]
