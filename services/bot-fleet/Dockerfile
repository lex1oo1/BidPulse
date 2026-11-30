# syntax=docker/dockerfile:1

FROM golang:1.24-alpine@sha256:8bee1901f1e530bfb4a7850aa7a479d17ae3a18beb6e09064ed54cfd245b7191 AS builder
WORKDIR /workspace/services/bot-fleet

COPY services/bot-fleet/go.mod services/bot-fleet/go.sum ./
RUN go mod download

COPY services/bot-fleet ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/bot-fleet ./cmd/bot-fleet

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
USER nonroot:nonroot
WORKDIR /app

COPY --from=builder /out/bot-fleet /app/bot-fleet

EXPOSE 8090 9102
ENTRYPOINT ["/app/bot-fleet"]
