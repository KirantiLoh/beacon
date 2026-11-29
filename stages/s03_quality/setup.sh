#!/usr/bin/env bash
# Stage s03 setup: runs your cleaner on the s01 corpus against LocalStack (AWS_ENDPOINT_URL).
set -euo pipefail
if [ ! -d cmd/clean ]; then echo "cmd/clean does not exist yet: build it (see stages/s03_quality/README.md)"; exit 1; fi
go run ./cmd/clean
