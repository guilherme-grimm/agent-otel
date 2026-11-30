# syntax=docker/dockerfile:1
FROM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG VERSION=dev
ARG COMMIT=none
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    MODULE="$(go list -m)" && \
    CGO_ENABLED=0 go build -trimpath \
      -ldflags "-s -w -X ${MODULE}/internal/buildinfo.Version=${VERSION} -X ${MODULE}/internal/buildinfo.Commit=${COMMIT}" \
      -o /out/sidecar ./cmd/sidecar

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/sidecar /sidecar
ENV AGENT_OTEL_LISTEN_ADDR=0.0.0.0:4820
EXPOSE 4820
USER nonroot:nonroot
ENTRYPOINT ["/sidecar"]
CMD ["serve"]
