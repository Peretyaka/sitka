# Збирати з кореня репозиторію: docker build -f core/Dockerfile .
FROM golang:1.27 AS build
WORKDIR /src
COPY core/go.mod core/go.sum ./
RUN go mod download
COPY core ./
RUN CGO_ENABLED=0 go build -trimpath -o /sitka-coordinator ./cmd/sitka-coordinator

FROM scratch
COPY --from=build /sitka-coordinator /sitka-coordinator
USER 65532:65532
ENTRYPOINT ["/sitka-coordinator"]
