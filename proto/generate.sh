#!/usr/bin/env bash
# Regenerates the gRPC stubs for both services from the .proto contract.
#
# Requirements:
#   - protoc on PATH
#   - Go plugins: go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
#                 go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
#   - Python: grpcio-tools (an apps/ai dev dependency)
#
# Generated code IS committed, so building the services needs no protoc.
set -euo pipefail

cd "$(dirname "$0")/.."   # repo root

PROTO="proto/businesslens/v1/ai.proto"

export PATH="$(go env GOPATH)/bin:$PATH"

echo "==> Go stubs -> proto/gen/go"
mkdir -p proto/gen/go
protoc -I proto \
  --go_out=proto/gen/go --go_opt=paths=source_relative \
  --go-grpc_out=proto/gen/go --go-grpc_opt=paths=source_relative \
  "$PROTO"

echo "==> Python stubs -> apps/ai/app/pb"
PB_DIR="apps/ai/app/pb"
mkdir -p "$PB_DIR"
touch "$PB_DIR/__init__.py"
apps/ai/.venv/Scripts/python.exe -m grpc_tools.protoc \
  -I proto/businesslens/v1 \
  --python_out="$PB_DIR" \
  --grpc_python_out="$PB_DIR" \
  --pyi_out="$PB_DIR" \
  ai.proto

# grpc_tools emits `import ai_pb2` (top-level); rewrite to a package-relative
# import so `from app.pb import ai_pb2_grpc` works.
sed -i 's/^import ai_pb2 as/from . import ai_pb2 as/' "$PB_DIR/ai_pb2_grpc.py"

echo "==> done"
