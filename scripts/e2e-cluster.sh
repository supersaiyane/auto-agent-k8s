#!/bin/sh
# Shared by disposable cluster tests. Do not adopt existing clusters.
cluster_ca() {
	awk '$1 == "certificate-authority-data:" {print $2}' "$1"
}

cleanup_test_cluster() {
	result=$?
	trap - EXIT
	if [ "$created" = yes ]; then
		if [ "${KEEP:-0}" = 1 ]; then
			echo "Keeping $CLUSTER. Retrieve credentials with kind get kubeconfig --name $CLUSTER" >&2
		elif kind get kubeconfig --name "$CLUSTER" > "$test_dir/current" &&
			[ -n "$original_ca" ] && [ "$(cluster_ca "$test_dir/current")" = "$original_ca" ]; then
			kind delete cluster --name "$CLUSTER" || result=1
		else
			echo "Cannot confirm ownership of $CLUSTER. Skipping deletion." >&2
			result=1
		fi
	fi
	rm -rf "$test_dir"
	exit "$result"
}

create_test_cluster() {
	create_test_cluster_with_config ""
}

create_test_cluster_with_config() {
	case "$CLUSTER" in
		''|-*|*-|*[!a-z0-9-]*) fail "invalid disposable cluster name" ;;
	esac
	existing=$(kind get clusters) || fail "cannot list kind clusters"
	while IFS= read -r name; do
		if [ "$name" = "$CLUSTER" ]; then
			fail "kind cluster $CLUSTER already exists. Choose a fresh CLUSTER name."
		fi
	done <<NAMES
$existing
NAMES

	test_dir=$(mktemp -d)
	created=no
	original_ca=
	trap cleanup_test_cluster EXIT
	KUBECONFIG="$test_dir/config"
	export KUBECONFIG
	log "creating kind cluster $CLUSTER"
	if [ -n "$1" ]; then
		kind create cluster --name "$CLUSTER" --wait 120s --config "$1"
	else
		kind create cluster --name "$CLUSTER" --wait 120s
	fi || fail "kind creation failed, skipping deletion"
	created=yes
	original_ca=$(cluster_ca "$KUBECONFIG")
	[ -n "$original_ca" ] || fail "missing test cluster CA"
}
