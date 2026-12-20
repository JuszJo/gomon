#!/usr/bin/env bash
set -euo pipefail

go build -tags netgo -ldflags '-s -w' -o outbox ./cmd/outbox

# cd cmd/outbox && go build -tags netgo -ldflags '-s -w' -o /app/outbox .