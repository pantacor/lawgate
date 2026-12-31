#!/usr/bin/env bash
set -euo pipefail

# The sharded path uses Linux sessions. Keep the ordinary Go command on
# smaller machines and where the session utilities are unavailable.
can_shard() {
    local cpus tool
    cpus=$(nproc 2>/dev/null) || return 1
    [[ $cpus =~ ^[1-9][0-9]{0,8}$ ]] && (( cpus > 4 )) || return 1
    for tool in setsid ps; do
        command -v "$tool" >/dev/null || return 1
    done
    for tool in pgrep pkill; do
        [[ $("$tool" --help 2>/dev/null) == *--ignore-ancestors* ]] || return 1
    done
}

# Called by the invoking shell's signal traps.
# shellcheck disable=SC2329
remember_signal() {
    if (( cancelled == 0 )); then
        cancelled=$1
        # Asynchronous Bash children may inherit an ignored SIGINT.
        if [[ -n $leader ]]; then
            kill -TERM "$leader" 2>/dev/null || true
        fi
    fi
}

launch() {
    if ! can_shard; then
        echo "Running standard Go race tests"
        exec go test -race -count=1 ./...
    fi

    local scratch="" leader="" cancelled=0 result=0
    trap 'remember_signal 129' HUP
    trap 'remember_signal 130' INT
    trap 'remember_signal 143' TERM
    trap 'if [[ -n $scratch ]]; then rm -rf -- "$scratch"; fi' EXIT
    # The allocator must publish the path even if the terminal sends a signal.
    scratch=$(trap '' HUP INT TERM; mktemp -d)
    if [[ $scratch != /* ]]; then
        scratch="$PWD/$scratch"
    fi
    if (( cancelled != 0 )); then
        exit "$cancelled"
    fi

    set +m
    (exec setsid bash "$0" --worker "$scratch") &
    leader=$!
    if (( cancelled != 0 )); then
        kill -TERM "$leader" 2>/dev/null || true
    fi
    while true; do
        result=0
        wait "$leader" || result=$?
        if (( cancelled == 0 )) || ! kill -0 "$leader" 2>/dev/null; then
            break
        fi
    done
    leader=""
    if (( cancelled != 0 )); then
        exit "$cancelled"
    fi
    exit "$result"
}

if [[ ${1:-} != --worker ]]; then
    launch
fi

scratch=$2
export GOTMPDIR="${GOTMPDIR:-$scratch}"
sid=$(ps -o sid= -p "$$")
if [[ ${sid//[[:space:]]/} != "$$" ]]; then
    echo "Sharded Go tests require a private process session" >&2
    exit 1
fi

declare -A printed
supplied_logs=()
# Called when the isolated worker exits.
# shellcheck disable=SC2329
cleanup() {
    local status=$1 result=0 deadline log
    trap - EXIT
    trap '' HUP INT TERM PIPE
    pkill -TERM -A -s "$$" '.*' || result=$?
    if (( result == 0 )); then
        deadline=$((SECONDS + 2))
        while (( SECONDS < deadline )) && pgrep -A -s "$$" '.*' >/dev/null; do
            sleep 0.05
        done
        result=0
        pkill -KILL -A -s "$$" '.*' || result=$?
    fi
    if (( result > 1 )); then
        echo "Could not signal the Go test session" >&2 || true
        (( status != 0 )) || status=1
    fi
    wait || true
    for log in "${supplied_logs[@]}"; do
        if [[ -f $log && ! -v printed[$log] ]]; then
            printf '\n--- %s ---\n' "${log##*/}" || true
            cat "$log" || true
        fi
    done
    exit "$status"
}
trap 'cleanup "$?"' EXIT
trap 'exit 129' HUP
trap 'exit 143' TERM

capture() {
    local phase=$1 status=0 log="$scratch/$1.err"
    shift
    supplied_logs+=("$log")
    "$@" > "$scratch/$phase.out" 2> "$log" &
    wait "$!" || status=$?
    cat "$log"
    printed[$log]=1
    if (( status != 0 )); then
        printf '%s failed with exit %s\n' "$phase" "$status" >&2
    fi
    return "$status"
}

echo "Running sharded Go race tests"
capture version go version
cat "$scratch/version.out"
# Match the toolchain PATH that go test gives its test binary.
capture toolchain go env GOROOT
IFS= read -r go_root < "$scratch/toolchain.out"
export PATH="$go_root/bin:$PATH"
capture command-package go list -race ./cmd/lawgate
IFS= read -r command_package < "$scratch/command-package.out"
capture packages go list -race ./...
other_packages=()
found_command=false
while IFS= read -r package; do
    if [[ $package == "$command_package" ]]; then
        found_command=true
    elif [[ -n $package ]]; then
        other_packages+=("$package")
    fi
done < "$scratch/packages.out"
if [[ $found_command != true ]] || (( ${#other_packages[@]} == 0 )); then
    echo "Expected cmd/lawgate and other root-module packages" >&2
    exit 1
fi

start=$SECONDS
capture compile go test -race -c -o "$scratch/lawgate.test" ./cmd/lawgate
printf 'cmd/lawgate race build: %ss\n' "$((SECONDS - start))"

declare -A patterns=([replay]="" [mutation]="" [other]="")
cd ./cmd/lawgate
capture discovery "$scratch/lawgate.test" -test.list '^(Test|Fuzz|Example)'
cd ../..
discovered="$scratch/discovery.out"
if [[ ! -s $discovered ]]; then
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
done < "$discovered"

groups=(replay mutation other packages)
declare -A pids
shard_logs=()

start=$SECONDS
for group in replay mutation other; do
    if [[ -z ${patterns[$group]} ]]; then
        continue
    fi
    shard_logs+=("$scratch/$group.log")
    supplied_logs+=("$scratch/$group.log")
    (
        cd ./cmd/lawgate
        exec "$scratch/lawgate.test" -test.v -test.count=1 -test.timeout=10m \
            -test.paniconexit0 -test.run "^(${patterns[$group]})$"
    ) > "$scratch/$group.log" 2>&1 &
    pids[$group]=$!
done
supplied_logs+=("$scratch/packages.log")
go test -race -count=1 "${other_packages[@]}" > "$scratch/packages.log" 2>&1 &
pids[packages]=$!

status=0
for group in "${groups[@]}"; do
    if [[ -v pids[$group] ]]; then
        group_status=0
        wait "${pids[$group]}" || group_status=$?
        log="$scratch/$group.log"
        printf '\n--- %s (exit %s) ---\n' "$group" "$group_status"
        cat "$log"
        printed[$log]=1
        (( group_status == 0 )) || status=1
    fi
done
printf '\nParallel race tests: %ss\n' "$((SECONDS - start))"

LC_ALL=C sort "$discovered" > "$scratch/expected"
awk '/^=== RUN[[:space:]]/ && $3 !~ /\// { print $3 }' "${shard_logs[@]}" |
    LC_ALL=C sort > "$scratch/executed"
if ! diff -u "$scratch/expected" "$scratch/executed"; then
    echo "cmd/lawgate sharded runs did not start each discovered test exactly once" >&2
    status=1
fi
exit "$status"
