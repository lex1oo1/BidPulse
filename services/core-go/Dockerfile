# syntax=docker/dockerfile:1

FROM golang:1.26-alpine AS builder
WORKDIR /workspace

COPY contracts/gen/go ./contracts/gen/go
COPY services/core-go ./services/core-go

WORKDIR /workspace/services/core-go
RUN go mod download && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/core-go ./cmd/core-go

FROM gcr.io/distroless/static-debian12:nonroot
USER nonroot:nonroot
WORKDIR /app

COPY --from=builder /out/core-go /app/core-go

EXPOSE 8080 9090 9100
ENTRYPOINT ["/app/core-go"]
