#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
mkdir -p server/internal/api web/src/lib/api

go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.9.0 \
  -generate types -package api -o server/internal/api/types.gen.go api/openapi.yaml
web/node_modules/.bin/openapi-typescript api/openapi.yaml -o web/src/lib/api/schema.d.ts
