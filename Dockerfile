# syntax=docker/dockerfile:1

FROM golang:1.26 AS build
ARG SERVICE=stats-service
ARG GOPROXY=https://proxy.golang.org,direct
ARG VERSION=dev
WORKDIR /src

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X github.com/EvgenEng/ewm-go/internal/version.Version=${VERSION}" -o /out/service ./cmd/${SERVICE}

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/service /service
EXPOSE 8080 9090
ENTRYPOINT ["/service"]
