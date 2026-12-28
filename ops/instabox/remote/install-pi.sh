#!/bin/sh
# Install Pi inside the InstaBox machine if the template did not ship it.
set -eu
: "${PI_PACKAGE:?PI_PACKAGE is required}"

if command -v pi >/dev/null 2>&1; then
  echo "pi already installed"
  pi --version || true
  exit 0
fi
if ! command -v npm >/dev/null 2>&1; then
  echo 'npm not found in PATH' >&2
  exit 127
fi
npm install -g --ignore-scripts "$PI_PACKAGE"
pi --version
