#!/usr/bin/env bash
set -euo pipefail

if [ "${EVENT_NAME:-}" = "pull_request" ]; then
  files=${CHANGED_FILES-$(git diff --name-only --no-renames HEAD^1 HEAD)}
else
  files=""
fi

decide() {
  local run=true
  if [ "${EVENT_NAME:-}" = "pull_request" ] && ! grep -qE "$2" <<<"$files"; then
    run=false
  fi
  echo "$1=$run"
}

go='go\.(mod|sum)$'
decide code "^($go|Makefile$|VERSION$|main\.go$|.*-profiles\.json$|docs/openapi\.json$|(appliance|bootloaders|cmd|e2e|internal|raspberrypi|scripts|web|\.semgrep|\.github)/)"
decide boot "^($go|bootloaders/|e2e/|raspberrypi/|internal/(bsdboot|extractor|menulayout|nbd|netbind|nfs|proxydhcp|smb|uki|wim)/|internal/server/(boot_auth|bsdboot|locked_images|menu|menu_layout|menu_text)\.go$)"
decide database "^($go|internal/(admin|database|jobs|mirror|models|server|storage)/)"
decide docker "^($go|Dockerfile$|\.dockerignore$)"
decide ui "^($go|web/|ui-tests/|internal/(admin|auth|jobs|menulayout|mirror|models|server|storage)/)"
decide appliance "^appliance/"
