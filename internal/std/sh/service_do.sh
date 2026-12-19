# service.restart and service.reload: NAME ACTION
known "$1" || qb_fail "there is no service $1 on this host ($backend)" precondition
qb_service "$1" "$2" </dev/null >&2 || qb_fail "cannot $2 $1$(as_whom)"
qb_emit out backend "$backend"
