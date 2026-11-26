# syntax=docker/dockerfile:1

FROM hexpm/elixir:1.16.3-erlang-24.3.4.17-alpine-3.19.1 AS builder
WORKDIR /workspace

ENV MIX_ENV=prod

RUN apk add --no-cache build-base git && \
    mix local.hex --force && \
    mix local.rebar --force

COPY contracts/gen/elixir ./contracts/gen/elixir
COPY services/realtime-elixir ./services/realtime-elixir

WORKDIR /workspace/services/realtime-elixir
RUN mix deps.get --only prod && \
    mix deps.compile && \
    mix compile --warnings-as-errors && \
    mix release

FROM alpine:3.19 AS runtime
RUN apk add --no-cache libstdc++ openssl ncurses-libs && \
    addgroup -S bidpulse && adduser -S bidpulse -G bidpulse

WORKDIR /app
COPY --from=builder --chown=bidpulse:bidpulse /workspace/services/realtime-elixir/_build/prod/rel/realtime_elixir ./

USER bidpulse:bidpulse
ENV HOME=/app \
    MIX_ENV=prod \
    PHX_SERVER=true

EXPOSE 4000
CMD ["/app/bin/realtime_elixir", "start"]
