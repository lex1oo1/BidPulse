# syntax=docker/dockerfile:1

FROM golang:1.26-alpine@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab AS builder
WORKDIR /workspace

COPY contracts/gen/go ./contracts/gen/go
COPY services/core-go ./services/core-go

WORKDIR /workspace/services/core-go
RUN go mod download && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/core-go ./cmd/core-go

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
USER nonroot:nonroot
WORKDIR /app

COPY --from=builder /out/core-go /app/core-go

EXPOSE 8080 9090 9100
ENTRYPOINT ["/app/core-go"]
