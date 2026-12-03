#!/bin/sh
set -eu

# Apply pending migrations before the API starts. New Railway services cannot
# opt into Config as Code, so a platform pre-deploy hook is unavailable and the
# entrypoint owns this step. goose is idempotent, and a non-zero exit fails the
# container so a bad release never serves traffic.
if [ -n "${GOOSE_DBSTRING:-}" ]; then
	/app/goose up
fi

exec /app/api
