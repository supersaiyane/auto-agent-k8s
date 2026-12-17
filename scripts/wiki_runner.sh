#!/bin/sh
set -eu
work=$(mktemp -d)
TAG="wiki-$(python3 -c 'import secrets; print(secrets.token_hex(5))')"
export TAG
built=no
cleanup() {
    rm -rf "$work"
    if [ "$built" = yes ]; then
        docker image rm "auto-agent:$TAG" >/dev/null || echo "Could not remove local tag $TAG" >&2
    fi
}
trap cleanup EXIT
kind version
helm version --short
kubectl version --client
docker version --format '{{.Server.Version}}'
cp -R cmd internal go.mod go.sum Dockerfile "$work/"
docker build -t "auto-agent:$TAG" "$work"
built=yes
docker image inspect "auto-agent:$TAG" --format '{{.Id}} {{.Os}}/{{.Architecture}}'
if [ "${1:-}" = workload ]; then
    CLUSTER="agent-$TAG-workload" KEEP=0 sh scripts/e2e-workload.sh
    echo "PASS TEST-12 local workload and cluster cleanup"
    exit 0
fi
for method in script manual helm; do
    echo "DOC-06 starting $method"
    CLUSTER="agent-$TAG-$method" KEEP=0 sh scripts/e2e-wiki.sh "$method"
    echo "PASS DOC-06 $method"
done
