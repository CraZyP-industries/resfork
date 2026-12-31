#!/bin/sh
# ResFork image entrypoint.
#
# The image requires an access token for "serve" unless the operator opts out.
# Other commands (audit, unpack, ...) are passed straight to the binary.
# The token itself is never printed.

set -eu

is_serve=0
if [ "$#" -eq 0 ]; then
  is_serve=1
elif [ "$1" = "serve" ]; then
  is_serve=1
fi

truthy() {
  case "$(printf '%s' "${1:-}" | tr 'A-Z' 'a-z')" in
    1|true|yes|on) return 0 ;;
  esac
  return 1
}

if [ "$is_serve" -eq 1 ] && [ "${RESFORK_REQUIRE_TOKEN:-1}" != "0" ]; then
  has_token=0
  if [ -n "${RESFORK_AUTH_TOKEN:-}" ]; then
    has_token=1
  fi
  prev=""
  for arg in "$@"; do
    case "$arg" in
      --auth-token=?*|-auth-token=?*) has_token=1 ;;
    esac
    if [ "$prev" = "--auth-token" ] || [ "$prev" = "-auth-token" ]; then
      if [ -n "$arg" ]; then
        has_token=1
      fi
    fi
    prev="$arg"
  done
  if [ "$has_token" -eq 0 ] && [ -r /etc/retronas/resfork/config.yaml ]; then
    if grep -Eq '^[[:space:]]*(auth_token|token):[[:space:]]*[^[:space:]#]' /etc/retronas/resfork/config.yaml; then
      has_token=1
    fi
  fi
  if [ "$has_token" -eq 0 ]; then
    if truthy "${RESFORK_ALLOW_UNAUTHENTICATED:-}"; then
      echo "resfork: starting without an access token because RESFORK_ALLOW_UNAUTHENTICATED is set; anyone who can reach the port can use the API" >&2
    else
      echo "resfork: refusing to start serve without an access token." >&2
      echo "resfork: set RESFORK_AUTH_TOKEN to a secret value, or set RESFORK_ALLOW_UNAUTHENTICATED=1 to run without authentication as older images did." >&2
      exit 1
    fi
  fi
fi

exec /usr/local/bin/resfork "$@"
