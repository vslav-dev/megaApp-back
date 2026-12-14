#!/usr/bin/env bash
# Copies a stand's env file to its folder on the server, overwriting it (mode 600).
# The service reads it on its next start: the deploy that follows a push restarts it.
# Usage: tools/push-env.sh prod|test
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

case "${1:-}" in
  prod) file=.env.prod; target=/root/megaback/.env.prod ;;
  test) file=.env.test; target=/root/megatest/.env.test ;;
  *) echo "usage: tools/push-env.sh prod|test" >&2; exit 2 ;;
esac

[ -s "$file" ] || { echo "push-env: $file is missing or empty" >&2; exit 1; }
ssh vps-31 "umask 077 && cat > $target.tmp && mv $target.tmp $target" < "$file"
echo "push-env: $file -> vps-31:$target"
