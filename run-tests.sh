#!/usr/bin/env bash
set -euo pipefail

go test -tags=e2e -v -count=1 ./e2e/...