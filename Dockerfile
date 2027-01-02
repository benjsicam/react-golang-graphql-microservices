# syntax=docker/dockerfile:1

# One image definition for the gateway and every microservice: they share one Go module (the generated gRPC code and
# the libraries in internal/), so each image builds one of its commands, given as PACKAGE:
#
#   docker build --build-arg PACKAGE=microservices/users-svc -t users-svc .
#   docker build --build-arg PACKAGE=api-gateway -t api-gateway .
#
# The result is a static binary on a distroless image: no shell, no package manager, running as the nonroot user
# (UID 65532). Its health check is the binary itself: `<binary> healthcheck`.

ARG GO_VERSION=1.27

FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY gen ./gen
COPY internal ./internal
COPY microservices ./microservices
COPY api-gateway ./api-gateway

ARG PACKAGE
# The version the service reports in its traces (service.version), such as the commit. When empty, it reports the
# commit Go recorded in the binary, if any
ARG VERSION=""
ARG TARGETOS
ARG TARGETARCH

RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    test -n "${PACKAGE}" || (echo "Set the PACKAGE build argument, e.g. microservices/users-svc" && exit 1); \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w -X github.com/benjsicam/react-golang-graphql-microservices/internal/telemetry.Version=${VERSION}" \
      -o /out/app "./${PACKAGE}"

FROM gcr.io/distroless/static-debian13:nonroot

COPY --from=build /out/app /app

ENV APP_ENV=production

USER nonroot:nonroot

ENTRYPOINT ["/app"]
