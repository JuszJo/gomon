#!/usr/bin/env bash
set -euo pipefail

go build -tags netgo -ldflags '-s -w' -o outbox ./cmd/outbox/main.go