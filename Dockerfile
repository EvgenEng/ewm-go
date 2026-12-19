# syntax=docker/dockerfile:1

FROM golang:1.26 AS build
ARG SERVICE=stats-service
ARG GOPROXY=https://proxy.golang.org,direct
WORKDIR /src

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/service ./cmd/${SERVICE}

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/service /service
EXPOSE 8080 9090
ENTRYPOINT ["/service"]
