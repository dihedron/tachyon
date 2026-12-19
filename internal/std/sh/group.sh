# user.group: NAME STATE GID SYSTEM
name=$1 state=$2 gid=$3 system=$4

add() {
	if qb_have groupadd; then
		set --
		[ -z "$gid" ] || set -- "$@" -g "$gid"
		[ "$system" = 0 ] || set -- "$@" -r
		groupadd "$@" -- "$name"
	elif qb_have addgroup; then
		set --
		[ -z "$gid" ] || set -- "$@" -g "$gid"
		[ "$system" = 0 ] || set -- "$@" -S
		addgroup "$@" "$name"
	else
		echo "neither groupadd nor addgroup is installed" >&2
		return 1
	fi
}
remove() { if qb_have groupdel; then groupdel -- "$name"; else delgroup "$name"; fi; }

plan() {
	entry=$(in_file /etc/group "$name")
	if [ "$state" = absent ]; then
		if [ -n "$entry" ]; then
			need_root "removing a group"
			need "removing a group" "" groupdel delgroup
			change "remove group $name" remove
		fi
	elif [ -z "$entry" ]; then
		need_root "adding a group"
		need "adding a group" "" groupadd addgroup
		change "add group $name" add
	elif [ -n "$gid" ] && [ "$(gid_of "$name")" != "$gid" ]; then
		need_root "changing a group"
		need "changing the gid of group $name" "Alpine has it in the package shadow" groupmod
		change "gid of group $name: $(gid_of "$name") -> $gid" groupmod -g "$gid" -- "$name"
	fi
}
converge plan
[ "$state" = absent ] || qb_emit out gid "$(gid_of "$name")"
