# Build stage
FROM golang:1.22-alpine AS build
WORKDIR /src
# Copy module files first for better layer caching.
COPY go.mod ./
# (No go.sum yet: Phase 0 Go code is stdlib-only.)
RUN go mod download || true
COPY . .
RUN CGO_ENABLED=0 go build -o /out/api ./apps/api

# Runtime stage
FROM alpine:3.20
RUN adduser -D -u 10001 appuser
COPY --from=build /out/api /usr/local/bin/api
USER appuser
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/api"]
