# Build from the root of the repository: docker build -f core/Dockerfile .
FROM golang:1.27 AS build
WORKDIR /src
COPY core/go.mod core/go.sum ./
RUN go mod download
COPY core ./
RUN CGO_ENABLED=0 go build -trimpath -o /sitka-coordinator ./cmd/sitka-coordinator && \
    CGO_ENABLED=0 go build -trimpath -o / ./cmd/sitka ./cmd/sitkad

# A network node in a container: --target node
FROM scratch AS node
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /sitka /sitkad /
ENTRYPOINT ["/sitkad"]

FROM scratch
COPY --from=build /sitka-coordinator /sitka-coordinator
USER 65532:65532
ENTRYPOINT ["/sitka-coordinator"]
