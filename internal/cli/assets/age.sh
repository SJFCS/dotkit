#!/usr/bin/env bash
set -euo pipefail

usage() {
  echo "usage: $0 encrypt|decrypt /absolute/path/to/file" >&2
  exit 2
}

require_command() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "age.sh: required command not found: $1" >&2
    exit 127
  fi
}

require_value() {
  local name="$1"
  local value="$2"
  if [[ -z "$value" || "$value" == "null" ]]; then
    echo "age.sh: missing $name" >&2
    exit 1
  fi
}

bw_field() {
  local item_name="${DOTKIT_AGE_BW_ITEM:-age-main}"
  local field_name="$1"

  require_command bw
  require_command jq
  require_value "BW_SESSION" "${BW_SESSION:-}"

  local item
  item="$(bw get item "$item_name")"
  local value
  value="$(
    jq -er --arg field "$field_name" '
      (if type == "array" then
         if length == 1 then .[0] else error("expected exactly one item") end
       else
         .
       end)
      | .fields[]?
      | select(.name == $field)
      | .value
    ' <<<"$item"
  )"
  require_value "field $field_name on Bitwarden item $item_name" "$value"
  printf '%s\n' "$value"
}

public_key() {
  if [[ -n "${DOTKIT_AGE_PUBLIC_KEY:-}" ]]; then
    printf '%s\n' "$DOTKIT_AGE_PUBLIC_KEY"
    return
  fi
  bw_field "${DOTKIT_AGE_BW_PUBLIC_FIELD:-public_key}"
}

private_key() {
  if [[ -n "${DOTKIT_AGE_PRIVATE_KEY:-}" ]]; then
    printf '%s\n' "$DOTKIT_AGE_PRIVATE_KEY"
    return
  fi
  bw_field "${DOTKIT_AGE_BW_PRIVATE_FIELD:-private_key}"
}

file_mode() {
  if stat -f '%Lp' "$1" >/dev/null 2>&1; then
    stat -f '%Lp' "$1"
  else
    stat -c '%a' "$1"
  fi
}

[[ $# -eq 2 ]] || usage

action="$1"
file="$2"

case "$action" in
  encrypt|decrypt) ;;
  *) usage ;;
esac

if [[ "$file" != /* ]]; then
  echo "age.sh: file path must be absolute: $file" >&2
  exit 2
fi
if [[ ! -f "$file" ]]; then
  echo "age.sh: input file does not exist: $file" >&2
  exit 1
fi

require_command age

mode="$(file_mode "$file")"
temp="$(mktemp "${file}.age.XXXXXX")"
trap 'rm -f "$temp"' EXIT

case "$action" in
  encrypt)
    recipient="$(public_key)"
    age -r "$recipient" -o "$temp" -- "$file"
    ;;
  decrypt)
    identity="$(private_key)"
    age -d -i <(printf '%s\n' "$identity") -o "$temp" -- "$file"
    ;;
esac

chmod "$mode" "$temp"
mv -f "$temp" "$file"
trap - EXIT
