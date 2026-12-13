# syntax=docker/dockerfile:1.7
# The standalone fake GitHub, for the k3d suite (test/k3d). Never
# published: `just k3d-e2e-up` builds it and imports it into the cluster.
FROM golang:1.26.11 AS build
WORKDIR /src
COPY go.* ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/fakegithub ./test/fakegithub/cmd/fakegithub

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/fakegithub /usr/local/bin/fakegithub
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/fakegithub"]
