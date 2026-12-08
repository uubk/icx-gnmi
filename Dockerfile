# syntax=docker/dockerfile:1

# The gateway, static, for the target platform.
FROM --platform=$BUILDPLATFORM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
# VERSION and REVISION are what the Bazel release build stamps from
# bazel/workspace_status.sh.
ARG TARGETOS TARGETARCH VERSION REVISION
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    pkg="$(go list -m)/gateway" && \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
        -ldflags "-s -w -X $pkg.stampedVersion=$VERSION -X $pkg.stampedRevision=$REVISION" \
        -o /out/icx-gnmi ./cmd/icx-gnmi

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/icx-gnmi /usr/local/bin/icx-gnmi
ENTRYPOINT ["/usr/local/bin/icx-gnmi"]
