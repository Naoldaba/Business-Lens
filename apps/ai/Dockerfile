FROM python:3.11-slim

# Install uv for fast, reproducible dependency management.
COPY --from=ghcr.io/astral-sh/uv:latest /uv /usr/local/bin/uv

WORKDIR /app
# Copy metadata first for layer caching.
COPY pyproject.toml ./
COPY uv.lock* ./
RUN uv sync --no-dev || uv sync

COPY . .

# gRPC interservice endpoint (the Go backend calls this).
EXPOSE 9001
# uv run ensures the project's virtualenv is used.
CMD ["uv", "run", "python", "-m", "app.server"]
