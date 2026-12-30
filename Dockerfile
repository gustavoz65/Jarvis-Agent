# syntax=docker/dockerfile:1
FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -o /out/ \
      -ldflags "-s -w -X github.com/gustavoz65/jarvis-agent/internal/app.Version=${VERSION} -X main.version=${VERSION}" \
      ./cmd/api ./cmd/worker ./cmd/gateway ./cmd/jarvis

RUN mkdir /workspace && mkdir -m 700 /backups

# The final image has no shell. The terminal tool therefore only offers what is installed on top.
FROM gcr.io/distroless/static-debian12:nonroot AS runtime
COPY --from=build /out/ /usr/local/bin/
COPY LICENSE NOTICE /licenses/
# A named volume mounted on one of these inherits its owner.
COPY --from=build --chown=nonroot:nonroot /workspace /workspace
COPY --from=build --chown=nonroot:nonroot /backups /backups
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/api"]
