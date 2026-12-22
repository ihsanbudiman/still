#!/bin/sh
set -eu
cd "$(dirname "$0")/../server"
go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1 generate
