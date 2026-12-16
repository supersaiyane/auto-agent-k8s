#!/bin/sh
# Package a copy of the chart for the image produced by this exact build.
# Usage: sh scripts/package-chart.sh REPOSITORY DIGEST COMMIT OUTPUT_DIRECTORY [VERSION]
set -eu
repo=${1:?image repository required}
digest=${2:?image digest required}
commit=${3:?commit required}
out=${4:?output directory required}
version="0.0.0-sha.$commit"
app_version="sha-$commit"
tag="sha-$(printf '%.7s' "$commit")"
if [ -n "${5:-}" ]; then
  version=$5
  app_version=$5
  tag=$5
fi
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp -R charts/auto-agent "$tmp/chart"
python3 - "$tmp/chart/values.yaml" "$repo" "$digest" "$commit" "$tag" <<'PY'
from pathlib import Path
import re
import sys

path, repo, digest, commit, tag = sys.argv[1:]
if not re.fullmatch(r"ghcr\.io/[a-z0-9._-]+/[a-z0-9._-]+", repo):
    raise SystemExit("invalid GHCR repository")
if not re.fullmatch(r"sha256:[a-f0-9]{64}", digest):
    raise SystemExit("invalid pushed digest")
if not re.fullmatch(r"[a-f0-9]{40}", commit):
    raise SystemExit("invalid source commit")
if tag != "sha-"+commit[:7] and not re.fullmatch(r"[0-9]+[.][0-9]+[.][0-9]+", tag):
    raise SystemExit("invalid release version")
values = Path(path)
image, sep, rest = values.read_text().partition("\n\n")
if not image.startswith("image:\n"):
    raise SystemExit("image defaults moved")
for field, value in (("repository",repo), ("digest",digest), ("tag",tag)):
    image, count = re.subn(rf"^  {field}: .*", f'  {field}: "{value}"', image, flags=re.M)
    if count != 1:
        raise SystemExit(f"expected exactly one image.{field}")
values.write_text(image + sep + rest)
PY
helm lint "$tmp/chart"
helm package "$tmp/chart" --version "$version" --app-version "$app_version" --destination "$tmp"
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
