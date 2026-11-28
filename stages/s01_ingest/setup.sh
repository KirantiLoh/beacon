#!/usr/bin/env bash
# Stage s01 setup: runs your ingester against LocalStack (AWS_ENDPOINT_URL).
set -euo pipefail
if [ ! -d cmd/ingest ]; then echo "cmd/ingest does not exist yet: build it (see stages/s01_ingest/README.md)"; exit 1; fi
go run ./cmd/ingest
