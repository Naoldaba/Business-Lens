# Build stage
FROM golang:1.22-alpine AS build
ENV GOTOOLCHAIN=local
WORKDIR /src
# Copy module files first for better layer caching.
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /out/api ./apps/api

# Runtime stage
FROM alpine:3.20
RUN adduser -D -u 10001 appuser
COPY --from=build /out/api /usr/local/bin/api
USER appuser
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/api"]
