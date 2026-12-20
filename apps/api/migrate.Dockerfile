# Builds the one-shot migration runner (cmd/migrate). Run from the repo root so
# the whole Go module and the migrations directory are in the build context:
#   docker build -f apps/api/migrate.Dockerfile .
FROM golang:1.22-alpine AS build
ENV GOTOOLCHAIN=local
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/migrate ./cmd/migrate

FROM alpine:3.20
RUN adduser -D -u 10001 appuser
COPY --from=build /out/migrate /usr/local/bin/migrate
# The migrations travel with the image so the runner is self-contained.
COPY infra/migrations /migrations
ENV MIGRATIONS_DIR=/migrations
USER appuser
ENTRYPOINT ["/usr/local/bin/migrate"]
