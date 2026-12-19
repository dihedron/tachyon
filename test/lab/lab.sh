#!/usr/bin/env bash
# The quarterback lab: LXD virtual machines, one of each family, that plays and
# tests act on over SSH. See .specs/quarterback-lab.md and "lab.sh help".
# Borrowed from the labs of ligo, veho and lxd-spiffe: the settings, the output
# helpers, the LXD objects and their tag, the preflight and the snapshots.
# shellcheck disable=SC2015 # "check && ok || fail": ok does not fail
set -euo pipefail

LAB_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd "$LAB_DIR/../.." && pwd)"
TAG=user.quarterback-lab
SNAPSHOT=baseline

usage() {
	cat <<USAGE
usage: lab.sh <command> [options]

  preflight          check that this machine can run the lab
  up                 build the lab, or complete a partial one, prepare the
                     machines with quarterback itself (prepare.star) and save
                     the baseline
  down               destroy the lab, after confirmation
  status             show the machines
  test [-run REGEX]  reset, then run the engine's tests against the machines
  play ARGS          quarterback play ARGS in this directory
  reset [NAME...]    return the machines, or some, to the baseline: those of
                     LAB_SNAPSHOTS from it, the others made again
  stop / start       stop the machines cleanly / start them as they were
  ssh NAME [CMD]     a root shell, or a command, through LXD's agent
  help               this text

settings: lab.env, overridden by lab.local.env and the environment
USAGE
}

# --- Settings and output ------------------------------------------------------

load_settings() {
	local name pair saved=()
	for name in $(compgen -A export LAB_); do saved+=("$name=${!name}"); done
	# shellcheck source=lab.env
	source "$LAB_DIR/lab.env"
	if [[ -f "$LAB_DIR/lab.local.env" ]]; then
		# shellcheck disable=SC1091
		source "$LAB_DIR/lab.local.env"
	fi
	for pair in "${saved[@]}"; do printf -v "${pair%%=*}" '%s' "${pair#*=}"; done
	[[ "$LAB_STATE_DIR" = /* ]] || LAB_STATE_DIR="$LAB_DIR/$LAB_STATE_DIR"
}

section() { printf '\n%s\n' "$*"; }
info() { printf '        %s\n' "$*"; }
die() {
	printf 'error: %s\n' "$*" >&2
	exit 1
}
CHECK_FAILS=0
ok() { printf '  ok    %s\n' "$*"; }
fail() {
	printf '  fail  %s\n' "$*"
	CHECK_FAILS=$((CHECK_FAILS + 1))
}

# --- The machines -------------------------------------------------------------

names() { tr ' ' '\n' <<<"$LAB_MACHINES" | cut -d= -f1; }
# spec NAME: its NAME=IMAGE@HOST.
spec() { tr ' ' '\n' <<<"$LAB_MACHINES" | grep "^$1=" || die "no machine \"$1\": $(names | xargs)"; }
image() { spec "$1" | sed 's/^[^=]*=//; s/@.*//'; }
address() { printf '%s.%s' "${LAB_SUBNET%.*}" "$(spec "$1" | sed 's/.*@//')"; }

# --- LXD ----------------------------------------------------------------------

# lxc: the snap's command, or the program inside the snap where snaps cannot
# start (a session without capabilities). Never reads standard input unless
# LAB_STDIN is set: some commands take YAML from it.
LXC=(lxc)
find_lxc() {
	command lxc query /1.0 >/dev/null 2>&1 </dev/null && return
	[[ -x /snap/lxd/current/bin/lxc ]] || return 0
	export LXD_DIR=/var/snap/lxd/common/lxd
	LXC=(/snap/lxd/current/bin/lxc)
}
lxc() { if [[ -n "${LAB_STDIN:-}" ]]; then "${LXC[@]}" "$@"; else "${LXC[@]}" "$@" </dev/null; fi; }
lxd() { lxc --project "$LAB_PROJECT" "$@"; }
exists() { lxd info "$1" >/dev/null 2>&1; }
running() { [[ "$(lxd list "^$1\$" -c s -f csv)" == RUNNING ]]; }
# ours KIND NAME: the object is the lab's.
ours() { [[ "$(lxc "$1" get "$2" "$TAG" 2>/dev/null)" == yes ]]; }
has_snapshot() { lxc query "/1.0/instances/$1/snapshots/$SNAPSHOT?project=$LAB_PROJECT" >/dev/null 2>&1; }

preflight() {
	section "Preflight"
	local tool kind name what mem disk dir
	[[ "$(uname -sm)" == "Linux x86_64" ]] && ok "Linux on x86-64" || fail "the lab needs Linux on x86-64, not $(uname -sm)"
	[[ -r /dev/kvm && -w /dev/kvm ]] && ok "/dev/kvm usable" || fail "/dev/kvm missing or not usable: enable virtualization, and join the kvm group"
	for tool in jq go ssh-keygen; do
		command -v "$tool" >/dev/null && ok "$tool" || fail "$tool not found: install it"
	done
	if ! lxc query /1.0 >/dev/null 2>&1; then
		fail "cannot reach LXD: install it (sudo snap install lxd --channel=5.21/stable), and join the lxd group (sudo usermod -aG lxd $(id -un), then log in again)"
		die "preflight: $CHECK_FAILS check(s) failed"
	fi
	what="$(lxc query /1.0 | jq -r .environment.server_version)"
	[[ "$(printf '%s\n5.21\n' "$what" | sort -V | head -1)" == 5.21 ]] && ok "LXD $what" || fail "LXD $what: the lab needs 5.21 or later"
	while read -r kind name; do
		if ! lxc "$kind" show "$name" >/dev/null 2>&1; then
			ok "$kind $name will be created"
		elif ours "$kind" "$name"; then
			ok "$kind $name is the lab's"
		else
			fail "$kind $name exists and is not the lab's: choose another name in lab.local.env"
		fi
	done <<<"storage $LAB_STORAGE_POOL
network $LAB_NETWORK
project $LAB_PROJECT"
	if ! ours network "$LAB_NETWORK" && ip -4 route | awk '{ print $1 }' | grep -qx "$LAB_SUBNET"; then
		fail "$LAB_SUBNET is already routed on this host: set LAB_SUBNET, and the addresses of inventory.star"
	fi
	if ! ours project "$LAB_PROJECT"; then
		mem=$(($(awk '/MemAvailable/ { print $2 }' /proc/meminfo) / 1024))
		what=$(($(names | wc -l) * 1024 + 2048))
		((mem >= what)) && ok "memory: $what MiB needed, $mem MiB available" || fail "memory: $what MiB needed, $mem MiB available"
		dir="${LAB_STORAGE_SOURCE:-/var/snap/lxd/common/lxd}"
		disk=$(($(df -Pk "$dir" | awk 'NR == 2 { print $4 }') / 1048576))
		# the pool stores the disks and the snapshots in full
		what=$((($(names | wc -l) + $(wc -w <<<"$LAB_SNAPSHOTS")) * ${LAB_DISK%GiB}))
		for name in $LAB_DATA_DISKS; do name="${name#*=}" what=$((what + ${name%GiB})); done
		((disk >= what)) && ok "disk: $what GiB needed, $disk GiB free under $dir" || fail "disk: $what GiB needed, $disk GiB free under $dir: set LAB_STORAGE_SOURCE"
	fi
	((CHECK_FAILS == 0)) || die "preflight: $CHECK_FAILS check(s) failed"
}

objects_up() {
	section "LXD"
	if ! ours storage "$LAB_STORAGE_POOL"; then
		local args=("$LAB_STORAGE_POOL" dir "$TAG=yes")
		[[ -z "$LAB_STORAGE_SOURCE" ]] || args+=("source=$LAB_STORAGE_SOURCE")
		lxc storage create "${args[@]}" >/dev/null
		info "storage pool $LAB_STORAGE_POOL created"
	fi
	if ! ours network "$LAB_NETWORK"; then
		lxc network create "$LAB_NETWORK" ipv4.address="${LAB_SUBNET%.*}.1/24" ipv4.nat=true \
			ipv6.address=none dns.domain=quarterback.lab "$TAG=yes" >/dev/null
		info "network $LAB_NETWORK created ($LAB_SUBNET)"
	fi
	if ! ours project "$LAB_PROJECT"; then
		lxc project create "$LAB_PROJECT" -c features.images=false -c features.profiles=true -c "$TAG=yes" >/dev/null
		lxd profile device add default root disk path=/ pool="$LAB_STORAGE_POOL" size="$LAB_DISK" >/dev/null
		info "project $LAB_PROJECT created"
	fi
}

# cloud_config NAME: a login user with the lab's key, an SSH server, and sudo
# or doas. Arch gets its own mirrors: the one of the image was out of reach
# (2026-12-19).
cloud_config() {
	local key sudo=sudo
	key="$(cat "$LAB_STATE_DIR/id_ed25519.pub")"
	[[ "$1" != alpine ]] || sudo=doas
	[[ "$1" != arch && "$1" != suse ]] || sudo="sudo, openssh"
	cat <<YAML
#cloud-config
ssh_pwauth: false
package_update: true
$([[ "$1" != arch ]] || echo "bootcmd: ['echo \"Server = https://fastly.mirror.pkgbuild.com/\\\$repo/os/\\\$arch\" >/etc/pacman.d/mirrorlist']")
packages: [$sudo$([[ "$sudo" == *openssh* ]] || echo ", openssh-server")]
users:
  - name: deploy
    shell: /bin/sh
    lock_passwd: false
    passwd: "*"
    ssh_authorized_keys: ["$key"]
runcmd:
  - |
    if command -v doas; then echo 'permit nopass deploy' >/etc/doas.conf; fi
    if command -v sudo; then
      mkdir -p /etc/sudoers.d
      echo 'deploy ALL=(ALL) NOPASSWD: ALL' >/etc/sudoers.d/deploy
      chmod 440 /etc/sudoers.d/deploy
    fi
    if command -v systemctl; then
      systemctl enable --now ssh || systemctl enable --now sshd
    else
      rc-update add sshd default
      rc-service sshd restart
    fi
YAML
}

machine_up() {
	local name="$1"
	if exists "$name"; then
		running "$name" || lxd start "$name"
		return
	fi
	info "$name: creating from $(image "$name") ($(address "$name"))"
	lxd init "$(image "$name")" "$name" --vm -c security.secureboot=false \
		-c limits.cpu="$LAB_CPUS" -c limits.memory="$LAB_MEMORY" \
		-c cloud-init.user-data="$(cloud_config "$name")" >/dev/null
	lxd config device add "$name" eth0 nic network="$LAB_NETWORK" name=eth0 ipv4.address="$(address "$name")" >/dev/null
	data_disk "$name"
	lxd start "$name"
}

# data_disk NAME: a new, empty second disk for the machines of LAB_DATA_DISKS.
# Snapshots do not cover it.
data_disk() {
	local size
	size="$(tr ' ' '\n' <<<"$LAB_DATA_DISKS" | sed -n "s/^$1=//p")"
	[[ -n "$size" ]] || return 0
	lxd config device remove "$1" data >/dev/null 2>&1 || :
	lxd storage volume delete "$LAB_STORAGE_POOL" "$1-data" >/dev/null 2>&1 || :
	lxd storage volume create "$LAB_STORAGE_POOL" "$1-data" --type=block size="$size" >/dev/null
	lxd config device add "$1" data disk pool="$LAB_STORAGE_POOL" source="$1-data" >/dev/null
}

# wait_for NAME: its agent answers, cloud-init is done and sshd listens.
wait_for() {
	local i try out rc
	# Arch restarts once in its first start, which cuts the answer short
	for try in 1 2 3; do
		for i in $(seq 1 90); do
			lxd exec "$1" -- true >/dev/null 2>&1 && break
			sleep 2
		done
		((i < 90)) || die "$1: the LXD agent does not answer"
		rc=0
		out="$(lxd exec "$1" -- cloud-init status --wait 2>&1)" || rc=$?
		# 2: done, with warnings
		((rc != 0 && rc != 2)) || break
		((try < 3)) || die "$1: cloud-init failed ($rc): $out (lab.sh ssh $1 cat /var/log/cloud-init-output.log)"
		sleep 10
	done
	for i in $(seq 1 60); do
		(exec 3<>"/dev/tcp/$(address "$1")/22") 2>/dev/null && return
		sleep 1
	done
	die "$1: nothing listens on port 22"
}

# trust: the host keys, read through LXD's agent and not from the network.
trust() {
	local name
	for name in $(names); do
		printf '%s %s\n' "$(address "$name")" "$(lxd exec "$name" -- cut -d ' ' -f 1,2 /etc/ssh/ssh_host_ed25519_key.pub)"
	done >"$LAB_STATE_DIR/known_hosts"
}

start_all() {
	local name
	for name in $(names); do running "$name" || lxd start "$name"; done
	for name in $(names); do wait_for "$name"; done
	# a restored disk takes its whole size in the pool until it is trimmed
	for name in $(names); do lxd exec "$name" -- fstrim / >/dev/null 2>&1 || info "$name: cannot trim its disk"; done
}

stop_all() {
	local name
	for name in $(names); do
		! running "$name" || lxd stop "$name" --timeout 60 || lxd stop "$name" --force
	done
}

require_lab() { [[ -f "$LAB_STATE_DIR/known_hosts" ]] || die "the lab is not built: run lab.sh up"; }

play() {
	(cd "$REPO_DIR" && go build -o "$LAB_STATE_DIR/quarterback" ./cmd/quarterback)
	(cd "$LAB_DIR" && "$LAB_STATE_DIR/quarterback" play "$@")
}

# --- Commands -----------------------------------------------------------------

cmd_up() {
	preflight
	mkdir -p "$LAB_STATE_DIR" && chmod 700 "$LAB_STATE_DIR"
	[[ -f "$LAB_STATE_DIR/id_ed25519" ]] || ssh-keygen -q -t ed25519 -N '' -C quarterback-lab -f "$LAB_STATE_DIR/id_ed25519"
	objects_up
	section "Machines"
	local name
	for name in $(names); do machine_up "$name"; done
	start_all
	trust
	section "Preparation"
	play run -o human prepare.star
	for name in $LAB_SNAPSHOTS; do
		if ! has_snapshot "$name"; then
			running "$name" && lxd stop "$name" --timeout 60
			lxd snapshot "$name" "$SNAPSHOT"
			info "$name: baseline saved"
		fi
	done
	start_all
	section "The lab is up"
}

cmd_reset() {
	require_lab
	local name which=("$@")
	(($#)) || mapfile -t which < <(names)
	for name in "${which[@]}"; do
		names | grep -qxF -- "$name" || die "reset: no machine $name in LAB_MACHINES"
	done
	for name in "${which[@]}"; do
		if has_snapshot "$name"; then
			! running "$name" || lxd stop "$name" --force
			lxd restore "$name" "$SNAPSHOT"
			data_disk "$name"
		else
			! exists "$name" || lxd delete "$name" --force
		fi
	done
	cmd_up
	info "${*:-the machines} back to the baseline"
}

cmd_test() {
	cmd_reset
	cd "$REPO_DIR"
	QUARTERBACK_LAB="$LAB_STATE_DIR" go test -count=1 -tags lab -v -timeout 60m ./internal/lab -run "${2:-TestMachines}"
}

cmd_down() {
	if [[ "$LAB_ASSUME_YES" != yes ]]; then
		local answer
		read -r -p "Destroy the quarterback lab (machines, network, project, pool, state)? [y/N] " answer
		[[ "$answer" == [yY]* ]] || die "cancelled"
	fi
	local name
	if ours project "$LAB_PROJECT"; then
		for name in $(lxd list -c n -f csv); do lxd delete "$name" --force && info "$name deleted"; done
		for name in $(lxd storage volume list "$LAB_STORAGE_POOL" type=custom -c n -f csv); do lxd storage volume delete "$LAB_STORAGE_POOL" "$name" >/dev/null; done
		lxd profile device remove default root >/dev/null
		lxc project delete "$LAB_PROJECT" >/dev/null
	fi
	! ours network "$LAB_NETWORK" || lxc network delete "$LAB_NETWORK" >/dev/null
	! ours storage "$LAB_STORAGE_POOL" || lxc storage delete "$LAB_STORAGE_POOL" >/dev/null
	rm -rf "$LAB_STATE_DIR"
	info "the lab is gone"
}

main() {
	local command="${1:-help}" name
	(($#)) && shift
	load_settings
	find_lxc
	case "$command" in
	preflight) preflight ;;
	up) cmd_up ;;
	down) cmd_down ;;
	status) lxd list -c nsN4 -f compact ;;
	test) cmd_test "$@" ;;
	play) require_lab && play "$@" ;;
	reset) cmd_reset "$@" ;;
	stop) stop_all ;;
	start) require_lab && start_all ;;
	ssh)
		name="${1:?ssh: which machine?}"
		shift
		(($#)) || set -- sh -l
		LAB_STDIN=1 lxd exec "$name" -- "$@"
		;;
	help | -h | --help) usage ;;
	*) usage >&2 && exit 2 ;;
	esac
}

main "$@"
