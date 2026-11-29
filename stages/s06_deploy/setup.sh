#!/usr/bin/env bash
# Stage s06 setup: runs your deploy script (build the Lambda, tflocal init + apply in infra/) against LocalStack.
set -euo pipefail
if [ ! -f deploy/local.sh ]; then echo "deploy/local.sh does not exist yet: build it (see stages/s06_deploy/README.md)"; exit 1; fi
bash deploy/local.sh
