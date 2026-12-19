# system.hostname: NAME
want=$1
have=$(uname -n)
kept=
if [ -f /etc/hostname ]; then
	kept=$(sed -n '/^[^#]/{p;q;}' /etc/hostname)
fi
put() {
	if [ -d /run/systemd/system ] && qb_have hostnamectl; then
		hostnamectl set-hostname "$want" || return 1
	elif qb_have hostname; then
		hostname "$want" || return 1
	else
		printf '%s\n' "$want" >/proc/sys/kernel/hostname || return 1
	fi
	# not by renaming: in a container it is a mount
	[ "$(cat /etc/hostname 2>/dev/null)" = "$want" ] || printf '%s\n' "$want" >/etc/hostname
}
if [ "$have" != "$want" ]; then
	need_root "setting the host name"
	change "hostname: $have -> $want" put
elif [ "$kept" != "$want" ]; then
	need_root "setting the host name"
	change "/etc/hostname: $kept -> $want" put
fi
