#!/usr/bin/env bash
# Each row supplies its own argument list. User input only selects a row.
set -eu
cd -- "$(dirname -- "$0")"

confirm() {
    local answer
    printf '%s [y/N] ' "$1"
    if ! IFS= read -r answer || [[ "$answer" != [yY] ]]; then
        echo "Cancelled."
        exit 0
    fi
}

row() {
    local id=$1 group=$2 description=$3 context answer
    shift 3
    if [[ "$choice" == --list ]]; then
        printf '%3s  %-9s %-28s %s\n' "$id" "$group" "${*##*/}" "$description"
        return
    fi
    [[ "$choice" == "$id" ]] || return 0
    echo "$description"
    case "$group" in
        Cluster)
            context=$(kubectl config current-context)
            [[ -n "$context" ]] || exit 1
            printf 'Type the current context "%s" to confirm this change: ' "$context"
            if ! IFS= read -r answer || [[ "$answer" != "$context" ]]; then
                echo "Cancelled."
                exit 0
            fi
            [[ "$(kubectl config current-context)" == "$context" ]] || exit 1
            export KUBE_CONTEXT="$context" HELM_KUBECONTEXT="$context"
            unset KUBECTL
            ;;
        Write) confirm "Change local files?" ;;
        Publish)
            printf 'Enter the full local image name with tag to publish: '
            IFS= read -r answer || exit 1
            [[ "$answer" =~ ^[a-zA-Z0-9][a-zA-Z0-9._:/-]*:[a-zA-Z0-9_.-]+$ ]] || {
                echo "Expected repository:tag" >&2
                exit 1
            }
            confirm "Push $answer?"
            set -- "$@" "$answer"
            ;;
    esac
    if [[ "$id" == 51 || "$id" == 52 ]] && command -v caffeinate >/dev/null 2>&1; then
        set -- caffeinate -i "$@"
    fi
    echo "Running $*"
    exec "$@"
}

menu() {
    row 1 Local 'Start here. Check safety logic without Docker.' make test-safety
    row 2 Local 'Run Go tests with race detection and coverage.' make test
    row 3 Local 'Check the dashboard in Chrome with Node.js.' make ui-test
    row 4 kind 'Test Helm installation and the dashboard.' make e2e
    row 5 kind 'Test installation from raw YAML.' make e2e-raw
    row 6 kind 'Run all seven safety scenarios.' make e2e-safety CASE=all
    row 7 kind 'Check that dry-run leaves the pod intact.' make e2e-safety CASE=dry-run
    row 8 kind 'Check that policy blocks repair.' make e2e-safety CASE=policy
    row 9 kind 'Check that out-of-scope pods stay intact.' make e2e-safety CASE=scope
    row 10 kind 'Verify exactly one allowed deletion.' make e2e-safety CASE=repair
    row 11 kind 'Test repair after permissions are revoked.' make e2e-safety CASE=rbac
    row 12 kind 'Check repair stops on a corrupt ledger.' make e2e-safety CASE=corrupt
    row 13 kind 'Check repair stops on a missing ledger.' make e2e-safety CASE=missing
    row 14 Write 'Run pre-push checks and regenerate YAML.' make verify
    row 15 Dev 'Install pinned Go tools in bin/tools.' make tools
    row 16 Dev 'Compile bin/auto-agent.' make build
    row 17 Dev 'Check Go code for common mistakes.' make vet
    row 18 Dev 'Lint Go changes against the base branch.' make lint
    row 19 Dev 'Scan Go dependencies for vulnerabilities.' make vuln
    row 20 Dev 'Check shell scripts with ShellCheck.' make lint-shell
    row 21 Dev 'Check documentation style.' make check-writing
    row 22 Dev 'Run tests and show coverage per function.' make test-cover
    row 23 Dev 'Check coverage thresholds after tests.' make coverage-check
    row 24 Dev 'Mutation-test safety code. Slow.' make mutation
    row 25 Helm 'Validate the chart.' make helm-lint
    row 26 Helm 'Preview rendered YAML locally.' make helm-template
    row 27 Write 'Regenerate deployment YAML from Helm.' make manifests
    row 28 Write 'Regenerate YAML and show deployment drift.' make check-manifests
    row 29 Write 'Update Go dependency files.' make tidy
    row 30 Write 'Rebuild the wiki changelog from Git.' make changelog
    row 31 Write 'Delete bin/ and coverage.out.' make clean
    row 32 Docker 'Build and tag the local agent image.' make docker
    row 33 Publish 'Push a tagged image to a registry.' docker push
    row 34 Cluster 'Install or upgrade the agent with Helm.' make helm-install
    row 35 Cluster 'Run the deployment and dashboard setup.' bash deployment/deploy.sh
    row 36 Cluster 'Create missing agent credentials.' sh deployment/ensure-secret.sh
    row 37 Cluster 'Install demo workloads on a test cluster.' bash deployment/test-apps/deploy-apps.sh
    row 38 Cluster 'Inject faults on a test cluster only.' bash deployment/test-apps/chaos-test.sh
    row 39 Cluster 'Remove demo workloads.' bash deployment/test-apps/remove-apps.sh
    row 40 Cluster 'Remove the agent and retain policies.' bash deployment/teardown.sh
    row 41 Local 'Check reloader logic without Docker.' make test-reloader
    row 42 kind 'Test workload reloads in disposable kind.' make e2e-reloader
    row 43 kind 'Check autoscaler ownership and audit redaction.' make e2e-safety CASE=review
    row 44 kind 'Test leader handoff, API loss and breaker reset.' make e2e-recovery
    row 45 kind 'Check failed rollout escalation and recovery.' make e2e-rollback
    row 46 kind 'Check PVC expansion approvals and refusals.' make e2e-pvc
    row 47 kind 'Check notification outages and recovery locally.' make e2e-delivery
    row 48 kind 'Run upgrade, 30 minute soak and platform checks in parallel.' make e2e-parallel
    row 49 kind 'Repeat only the 30 minute isolated soak.' make e2e-soak
    row 50 kind 'Verify wiki installs, dry-run evidence and cleanup.' make e2e-wiki
    row 51 kind 'Run all local automated test suites with parallel jobs and logs.' make test-local-all
    row 52 kind 'Test mixed workloads, watcher queue delay and policy conflicts.' make e2e-workload
}

show_menu() {
    choice=--list
    printf '%3s  %-9s %-28s %s\n' '#' 'Area' 'Command / script' 'When to run'
    menu
    echo 'kind uses disposable clusters and needs Docker. Cluster actions modify the current Kubernetes cluster.'
    echo 'CI workflows handle scale tests, chart packaging and signed release verification.'
}

if [[ $# == 0 ]]; then
    show_menu
    while true; do
        printf 'Select a number (0 or q to quit): '
        IFS= read -r choice || exit 0
        case "$choice" in
            0|q|Q) exit 0 ;;
            --list) show_menu; continue ;;
        esac
        menu
        echo "Invalid selection. Choose a number from the table."
    done
elif [[ $# == 1 ]]; then
    choice=$1
    case "$choice" in
        --list|-h|--help) show_menu; exit 0 ;;
        0|q|Q) exit 0 ;;
    esac
    menu
fi
echo "Usage: ./run.sh [--list | number]" >&2
exit 2
