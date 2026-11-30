# syntax=docker/dockerfile:1

FROM hexpm/elixir:1.18.3-erlang-27.3.4.3-alpine-3.21.5@sha256:b47ed79bd800af0354ff32c8ef3bcf3f5dfd63386e980e3d0f7a6f3bec530748 AS builder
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

FROM alpine:3.21.10@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab AS runtime
RUN apk add --no-cache libstdc++ openssl ncurses-libs && \
    addgroup -S bidpulse && adduser -S bidpulse -G bidpulse

WORKDIR /app
COPY --from=builder /workspace/services/realtime-elixir/_build/prod/rel/realtime_elixir ./
RUN chgrp bidpulse /app/releases/COOKIE && chmod 0440 /app/releases/COOKIE

USER bidpulse:bidpulse
ENV HOME=/tmp \
    RELEASE_TMP=/tmp \
    RELEASE_DISTRIBUTION=none \
    MIX_ENV=prod \
    PHX_SERVER=true

EXPOSE 4000
CMD ["/app/bin/realtime_elixir", "start"]
