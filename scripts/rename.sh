#!/usr/bin/env bash
# Rename the project everywhere: product name, binary, env prefix, module path.
#
#   scripts/rename.sh <new-name> [new-module-path]
#
# The module path defaults to the current one with its last element replaced.
# The env var prefix is derived from the name at runtime (buildinfo.EnvPrefix).
set -euo pipefail

new_name="${1:?usage: rename.sh <new-name> [new-module-path]}"
root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

old_name="$(sed -n 's/^const Name = "\(.*\)"$/\1/p' internal/buildinfo/buildinfo.go)"
old_module="$(go list -m)"
new_module="${2:-${old_module%/*}/${new_name}}"

if [[ -z "$old_name" ]]; then
  echo "could not read current name from internal/buildinfo/buildinfo.go" >&2
  exit 1
fi
if [[ "$old_name" == "$new_name" && "$old_module" == "$new_module" ]]; then
  echo "nothing to do"
  exit 0
fi

old_env="$(tr '[:lower:]-' '[:upper:]_' <<<"$old_name")_"
new_env="$(tr '[:lower:]-' '[:upper:]_' <<<"$new_name")_"

echo "name:   $old_name -> $new_name"
echo "module: $old_module -> $new_module"
echo "env:    $old_env -> $new_env"

mapfile -t files < <(
  grep -rlI --exclude-dir=.git --exclude-dir=bin --exclude-dir=dist \
    -e "$old_module" -e "$old_name" -e "$old_env" .
)

# Module path first: it usually contains the name.
for f in "${files[@]}"; do
  sed -i \
    -e "s#${old_module}#${new_module}#g" \
    -e "s#${old_name}#${new_name}#g" \
    -e "s#${old_env}#${new_env}#g" \
    "$f"
done

go mod tidy
echo "done: ${#files[@]} files updated. Review with 'git diff' and run 'make ci'."
