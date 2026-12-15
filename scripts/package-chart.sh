#!/bin/sh
# Package a copy of the chart for the image produced by this exact build.
# Usage: sh scripts/package-chart.sh REPOSITORY DIGEST COMMIT OUTPUT_DIRECTORY
set -eu
repo=${1:?image repository required}
digest=${2:?image digest required}
commit=${3:?commit required}
out=${4:?output directory required}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp -R charts/auto-agent "$tmp/chart"
python3 - "$tmp/chart/values.yaml" "$repo" "$digest" "$commit" <<'PY'
from pathlib import Path
import re
import sys

path, repo, digest, commit = sys.argv[1:]
if not re.fullmatch(r"ghcr\.io/[a-z0-9._-]+/[a-z0-9._-]+", repo):
    raise SystemExit("invalid GHCR repository")
if not re.fullmatch(r"sha256:[a-f0-9]{64}", digest):
    raise SystemExit("invalid pushed digest")
if not re.fullmatch(r"[a-f0-9]{40}", commit):
    raise SystemExit("invalid source commit")
values = Path(path)
image, sep, rest = values.read_text().partition("\n\n")
if not image.startswith("image:\n"):
    raise SystemExit("image defaults moved")
for field, value in (("repository",repo), ("digest",digest), ("tag","sha-"+commit[:7])):
    image, count = re.subn(rf"^  {field}: .*", f'  {field}: "{value}"', image, flags=re.M)
    if count != 1:
        raise SystemExit(f"expected exactly one image.{field}")
values.write_text(image + sep + rest)
PY
version="0.0.0-sha.$commit"
helm lint "$tmp/chart"
helm package "$tmp/chart" --version "$version" --app-version "sha-$commit" --destination "$tmp"
archive="$tmp/auto-agent-$version.tgz"
for role in controller daemonset; do
 helm template auto-agent "$archive" --show-only "templates/$role.yaml" > "$tmp/$role"
 awk -v ref="\"$repo@$digest\"" '
  $1 == "-" && $2 == "name:" { agent = ($3 == "agent") }
  agent && $1 == "image:" { if ($2 != ref) exit 1; found++; agent=0 }
  END { if (found != 1) exit 1 }
 ' "$tmp/$role" || { echo "unexpected agent image in $role" >&2; exit 1; }
done
mkdir -p "$out"
cp "$archive" "$out/"
echo "Verified packaged controller and node image $repo@$digest"
