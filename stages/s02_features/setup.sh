#!/usr/bin/env bash
# Stage s02 setup: runs your feature job against LocalStack (AWS_ENDPOINT_URL).
set -euo pipefail
if [ ! -d cmd/features ]; then echo "cmd/features does not exist yet: build it (see stages/s02_features/README.md)"; exit 1; fi
go run ./cmd/features
