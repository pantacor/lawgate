#!/usr/bin/env bash
set -euo pipefail

scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT

printf 'Runner logical CPUs: %s\n' "$(nproc)"
go version
# Match the toolchain PATH that go test gives its test binary.
go_root=$(go env GOROOT)
export PATH="$go_root/bin:$PATH"

command_package=$(go list -race ./cmd/lawgate)
packages=$(go list -race ./...)
other_packages=()
found_command=false
while IFS= read -r package; do
    if [[ $package == "$command_package" ]]; then
        found_command=true
    elif [[ -n $package ]]; then
        other_packages+=("$package")
    fi
done <<< "$packages"
if ! $found_command || (( ${#other_packages[@]} == 0 )); then
    echo "Expected cmd/lawgate and other root-module packages" >&2
    exit 1
fi

start=$SECONDS
go test -race -c -o "$scratch/lawgate.test" ./cmd/lawgate
printf 'cmd/lawgate race build: %ss\n' "$((SECONDS - start))"

declare -A patterns=([replay]="" [mutation]="" [other]="")
(cd cmd/lawgate && "$scratch/lawgate.test" -test.list '^(Test|Fuzz|Example)') > "$scratch/discovered"
if [[ ! -s $scratch/discovered ]]; then
    echo "No cmd/lawgate tests discovered" >&2
    exit 1
fi
while IFS= read -r name; do
    if [[ ! $name =~ ^(Test|Fuzz|Example)[[:alnum:]_]*$ ]]; then
        printf 'Unexpected cmd/lawgate test name: %s\n' "$name" >&2
        exit 1
    fi
    case "$name" in
        *Replay*|*Reapproved*) group=replay ;;
        *Mutation*|*Bite*) group=mutation ;;
        *) group=other ;;
    esac
    patterns[$group]+="${patterns[$group]:+|}$name"
done < "$scratch/discovered"

groups=(replay mutation other packages)
declare -A pids
shard_logs=()

print_log() {
    local group=$1
    printf '\n--- %s ---\n' "$group"
    cat "$scratch/$group.log"
}

# Invoked by the signal traps below.
# shellcheck disable=SC2329
cancel() {
    local status=$1 group
    trap '' INT TERM
    for group in "${!pids[@]}"; do
        kill "${pids[$group]}" 2>/dev/null || true
    done
    for group in "${groups[@]}"; do
        if [[ -v pids[$group] ]]; then
            wait "${pids[$group]}" || true
            print_log "$group"
        fi
    done
    exit "$status"
}
trap 'cancel 130' INT
trap 'cancel 143' TERM

start=$SECONDS
for group in replay mutation other; do
    if [[ -z ${patterns[$group]} ]]; then
        continue
    fi
    shard_logs+=("$scratch/$group.log")
    (
        cd cmd/lawgate
        exec "$scratch/lawgate.test" -test.v -test.count=1 -test.timeout=10m \
            -test.paniconexit0 -test.run "^(${patterns[$group]})$"
    ) > "$scratch/$group.log" 2>&1 &
    pids[$group]=$!
done
go test -race -count=1 "${other_packages[@]}" > "$scratch/packages.log" 2>&1 &
pids[packages]=$!

status=0
for group in "${groups[@]}"; do
    if [[ -v pids[$group] ]]; then
        wait "${pids[$group]}" || status=1
        unset 'pids[$group]'
        print_log "$group"
    fi
done
printf '\nParallel race tests: %ss\n' "$((SECONDS - start))"

LC_ALL=C sort "$scratch/discovered" > "$scratch/expected"
awk '/^=== RUN[[:space:]]/ && $3 !~ /\// { print $3 }' "${shard_logs[@]}" |
    LC_ALL=C sort > "$scratch/executed"
if ! diff -u "$scratch/expected" "$scratch/executed"; then
    echo "cmd/lawgate sharded runs did not start each discovered test exactly once" >&2
    status=1
fi
exit "$status"
