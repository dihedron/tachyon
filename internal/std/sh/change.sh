# change.sh: ahead of the scriptlets that find out what to change and make it.
# The first argument is check or apply.
mode=$1
shift

# converge PLAN: runs PLAN, a function that calls the ones below. In apply mode
# it runs twice: the first time to find out whether everything it needs is
# there, so that nothing is left half changed, the second to make the changes.
converge() {
	if [ "$mode" = apply ]; then
		mode=preflight
		"$1"
		mode=apply
	fi
	"$1"
}

# change MESSAGE COMMAND...: reports a change, and makes it in apply mode.
change() {
	[ "$mode" != preflight ] || return 0
	message=$1
	shift
	qb_changed
	qb_diff "$message"
	if [ "$mode" = apply ]; then
		"$@" </dev/null >&2 3>&- || qb_fail "$message: failed$(as_whom)"
	fi
}

# as_whom explains a failure that may come from the lack of rights.
as_whom() { [ "$(id -u)" = 0 ] || printf ' as %s: it may need _become = True' "$(id -un)"; }

# unmet KIND MESSAGE: something is missing. Only a warning in check mode: an
# earlier operation of the play may bring it.
unmet() {
	if [ "$mode" = check ]; then
		qb_warn "$2"
	else
		qb_fail "$2" "$1"
	fi
}

# need WHAT HINT TOOL...: WHAT needs one of the tools; HINT may be empty.
need() {
	what=$1 hint=$2
	shift 2
	any=
	for tool; do
		! qb_have "$tool" || return 0
		any="$any${any:+ or }$tool"
	done
	unmet missing_tool "$what needs $any, which is not installed${hint:+: $hint}"
}

# need_root WHAT
need_root() {
	[ "$(id -u)" = 0 ] || qb_fail "$1 needs root, and this is $(id -un): pass _become = True" permission
}

# need_group NAME
need_group() {
	[ -n "$(gid_of "$1")" ] || unmet precondition "there is no group $1: user.group makes it"
}

# in_file FILE NAME: the line of passwd or group for a name.
in_file() { awk -F: -v n="$2" '$1 == n { print; exit }' "$1"; }

# gid_of GROUP: its number; nothing if there is no such group.
gid_of() {
	case $1 in
	*[!0-9]*) in_file /etc/group "$1" | cut -d : -f 3 ;;
	*) printf '%s\n' "$1" ;;
	esac
}
