module github.com/bidpulse/bidpulse/services/core-go

go 1.24

replace github.com/bidpulse/bidpulse/contracts/gen/go => ../../contracts/gen/go

require (
	github.com/bidpulse/bidpulse/contracts/gen/go v0.0.0-00010101000000-000000000000
	github.com/google/uuid v1.6.0
	github.com/jackc/pgx/v5 v5.7.2
	github.com/prometheus/client_golang v1.20.5
	github.com/redis/go-redis/v9 v9.7.0
	golang.org/x/crypto v0.32.0
	golang.org/x/time v0.9.0
	google.golang.org/grpc v1.85.0
	google.golang.org/protobuf v1.36.12
)
