# service.service: NAME STATE ENABLED DAEMON_RELOAD. STATE and ENABLED may be
# empty: then they stay as they are.
name=$1 state=$2 enabled=$3 reload=$4

# runlevels prints those of OpenRC that start the service: "NAME | LEVEL...".
runlevels() { rc-update show 2>/dev/null | awk -v n="$name" '$1 == n { for (i = 3; i <= NF; i++) print $i }'; }
enabled() {
	case $backend in
	systemd)
		case $(systemctl is-enabled -- "$name" 2>/dev/null || :) in
		enabled | enabled-runtime | alias | static | indirect | generated) return 0 ;;
		esac
		return 1
		;;
	openrc) [ -n "$(runlevels)" ] ;;
	sysv)
		for link in /etc/rc[2345].d/S[0-9][0-9]"$name"; do
			[ ! -e "$link" ] || return 0
		done
		return 1
		;;
	runit) [ -e "/etc/service/$name" ] || [ -e "/var/service/$name" ] ;;
	esac
}
enable() {
	case $backend in
	systemd) systemctl enable -- "$name" ;;
	openrc) rc-update add "$name" default ;;
	sysv)
		if qb_have update-rc.d; then
			update-rc.d "$name" defaults && update-rc.d "$name" enable
		elif qb_have chkconfig; then
			chkconfig "$name" on
		else
			return 1 # plan has checked
		fi
		;;
	runit)
		for d in /etc/service /var/service; do
			if [ -d "$d" ]; then
				ln -s "/etc/sv/$name" "$d/$name"
				return
			fi
		done
		return 1
		;;
	esac
}
disable() {
	case $backend in
	systemd) systemctl disable -- "$name" ;;
	openrc)
		for level in $(runlevels); do
			rc-update del "$name" "$level" || return 1
		done
		;;
	sysv)
		if qb_have update-rc.d; then update-rc.d "$name" disable; else chkconfig "$name" off; fi
		;;
	runit) rm -f "/etc/service/$name" "/var/service/$name" ;;
	esac
}

plan() {
	if [ "$reload" = 1 ]; then
		if [ "$backend" != systemd ]; then
			qb_fail "daemon_reload is for systemd, and this host runs $backend" precondition
		fi
		if systemctl show -p NeedDaemonReload -- "$name" 2>/dev/null | grep -q yes; then
			change "reload the units" systemctl daemon-reload
		fi
	fi
	if ! known "$name"; then
		unmet precondition "there is no service $name on this host ($backend)"
		qb_changed # check mode: what brings it may come earlier in the play
		return 0
	fi
	case $enabled in
	true | false)
		have=false
		! enabled || have=true
		if [ "$have" != "$enabled" ]; then
			[ "$backend" != sysv ] || need "enabling a service" "" update-rc.d chkconfig
			if [ "$enabled" = true ]; then
				change "$name: disabled -> enabled" enable
			else
				change "$name: enabled -> disabled" disable
			fi
		fi
		;;
	esac
	case $state in
	started) active "$name" || change "$name: stopped -> started" qb_service "$name" start ;;
	stopped) ! active "$name" || change "$name: started -> stopped" qb_service "$name" stop ;;
	esac
}
converge plan
qb_emit out backend "$backend"
if known "$name" && active "$name"; then qb_emit out active true; else qb_emit out active false; fi
if known "$name" && enabled; then qb_emit out enabled true; else qb_emit out enabled false; fi
