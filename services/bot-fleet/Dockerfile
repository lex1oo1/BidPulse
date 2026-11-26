# syntax=docker/dockerfile:1

FROM golang:1.24-alpine AS builder
WORKDIR /workspace/services/bot-fleet

COPY services/bot-fleet/go.mod services/bot-fleet/go.sum ./
RUN go mod download

COPY services/bot-fleet ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/bot-fleet ./cmd/bot-fleet

FROM gcr.io/distroless/static-debian12:nonroot
USER nonroot:nonroot
WORKDIR /app

COPY --from=builder /out/bot-fleet /app/bot-fleet

EXPOSE 8090 9102
ENTRYPOINT ["/app/bot-fleet"]
