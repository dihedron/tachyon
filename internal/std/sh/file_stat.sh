# file_stat: PATH SUM. What a path is, without following a symbolic link; with
# SUM = 1, the checksum of a file.
up=$(qb_dirname "$1")
# may a change be made in its directory?
if [ ! -d "$up" ]; then
	qb_emit out directory missing
elif [ ! -w "$up" ] || [ ! -x "$up" ]; then
	qb_emit out directory "$(id -un)"
fi
if [ -L "$1" ]; then
	type="link"
elif [ -f "$1" ]; then
	type="file"
elif [ -d "$1" ]; then
	type="directory"
elif [ -e "$1" ]; then
	type="other"
else
	# a directory that cannot be searched looks like a missing file
	if [ -d "$up" ] && [ ! -x "$up" ]; then
		qb_fail "$1: permission denied for $(id -un): it may need _become = True" permission
	fi
	qb_emit out type absent
	exit 0
fi
qb_emit out type "$type"
qb_emit out stat "$(qb_stat "$1")"
if stat -c %U / >/dev/null 2>&1; then
	qb_emit out owner "$(stat -c %U -- "$1")"
	qb_emit out group "$(stat -c %G -- "$1")"
	qb_emit out mtime "$(stat -c %Y -- "$1")"
elif stat -f %Su / >/dev/null 2>&1; then
	qb_emit out owner "$(stat -f %Su -- "$1")"
	qb_emit out group "$(stat -f %Sg -- "$1")"
	qb_emit out mtime "$(stat -f %m -- "$1")"
else
	# shellcheck disable=SC2012 # one known file, and only the first fields
	qb_emit out owner "$(ls -ld -- "$1" | awk '{ print $3; exit }')"
	# shellcheck disable=SC2012
	qb_emit out group "$(ls -ld -- "$1" | awk '{ print $4; exit }')"
fi
if [ "$type" = link ]; then
	if qb_have readlink; then
		qb_emit out target "$(readlink -- "$1")"
	else
		# shellcheck disable=SC2012
		qb_emit out target "$(ls -ld -- "$1" | sed 's/^.* -> //')"
	fi
fi
if [ "$2" = 1 ] && [ "$type" = file ]; then
	if [ ! -r "$1" ]; then
		qb_fail "$1: permission denied for $(id -un): it may need _become = True" permission
	fi
	sum=$(qb_sha256 "$1")
	qb_emit out sha256 "$sum"
fi
