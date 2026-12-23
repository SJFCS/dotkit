#!/usr/bin/env bash
set -euo pipefail

security_bin="${DOTKIT_BW_SECURITY_BIN:-/usr/bin/security}"

if ! password="$("$security_bin" find-generic-password -a "${USER:?}" -s bw-duriantouch -w)"; then
	echo "bw-keychain.sh: failed to read the Bitwarden master password from Keychain" >&2
	exit 1
fi

exec bw unlock --passwordfile <(printf '%s\n' "$password") --raw
