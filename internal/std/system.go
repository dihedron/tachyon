package std

import (
	"context"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dihedron/quarterback/pkg/sdk"
)

// ---- user ----

type userIn struct {
	Name       string     `quarterback:"name,required"`
	State      string     `quarterback:"state,enum=present|absent,default=present"`
	UID        *int       `quarterback:"uid"`
	Group      string     `quarterback:"group" doc:"primary group, by name or number (default: the one the host chooses)"`
	Groups     *[]string  `quarterback:"groups" doc:"supplementary groups, which must exist"`
	Append     bool       `quarterback:"append" doc:"keep the other supplementary groups of the user"`
	Shell      string     `quarterback:"shell"`
	Home       sdk.Path   `quarterback:"home"`
	Comment    string     `quarterback:"comment"`
	Password   sdk.Secret `quarterback:"password_hash" doc:"the password as /etc/shadow has it, never in clear"`
	System     bool       `quarterback:"system" doc:"make a system user"`
	CreateHome bool       `quarterback:"create_home,default=true" doc:"make the home directory of a new user"`
	RemoveHome bool       `quarterback:"remove_home" doc:"with state = \"absent\", remove the home directory too"`
}

type userOut struct {
	UID  int    `quarterback:"uid,known_after_apply" doc:"-1 for a user that does not exist"`
	GID  int    `quarterback:"gid,known_after_apply"`
	Home string `quarterback:"home,known_after_apply"`
}

type groupIn struct {
	Name   string `quarterback:"name,required"`
	State  string `quarterback:"state,enum=present|absent,default=present"`
	GID    *int   `quarterback:"gid"`
	System bool   `quarterback:"system" doc:"make a system group"`
}

type groupOut struct {
	GID int `quarterback:"gid,known_after_apply" doc:"-1 for a group that does not exist"`
}

var accountPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,62}\$?$`)

// account checks the name of a user or a group, or a number.
func account(what, name string) error {
	if !accountPattern.MatchString(name) {
		return invalid("%s %q: want letters, digits, \"_\", \".\" and \"-\"", what, name)
	}
	return nil
}

// clean refuses what would break a line of /etc/passwd.
func clean(what, s string) error {
	if strings.ContainsAny(s, ":\n") || strings.HasPrefix(s, "-") {
		return invalid("%s %q: it cannot have a colon or a line break, or start with a dash", what, s)
	}
	return nil
}

func number(p *int) (string, error) {
	if p == nil {
		return "", nil
	}
	if *p < 0 {
		return "", invalid("%d: a number cannot be negative", *p)
	}
	return strconv.Itoa(*p), nil
}

func userOps() []sdk.Operation {
	return []sdk.Operation{
		scripted("user", "Make, change or remove a local user", userScript, func(o *sdk.Output) (userOut, error) {
			return userOut{UID: id(o.Get("uid")), GID: id(o.Get("gid")), Home: o.Get("home")}, nil
		}),
		scripted("group", "Make, change or remove a local group", func(in groupIn) (sdk.Script, error) {
			gid, err := number(in.GID)
			if err == nil {
				err = account("name", in.Name)
			}
			return sdk.Script{Name: "group", Text: text("group"), Args: []string{in.Name, in.State, gid, flag(in.System)}}, err
		}, func(o *sdk.Output) (groupOut, error) { return groupOut{GID: id(o.Get("gid"))}, nil }),
	}
}

func id(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return -1
	}
	return n
}

func userScript(in userIn) (s sdk.Script, err error) {
	if err := account("name", in.Name); err != nil {
		return s, err
	}
	uid, err := number(in.UID)
	if err != nil {
		return s, err
	}
	if in.Group != "" {
		if err := account("group", in.Group); err != nil {
			return s, err
		}
	}
	groups := "-"
	if in.Groups != nil {
		for _, g := range *in.Groups {
			if err := account("groups", g); err != nil {
				return s, err
			}
		}
		groups = strings.Join(*in.Groups, " ")
	}
	for what, v := range map[string]string{"shell": in.Shell, "home": string(in.Home), "comment": in.Comment} {
		if err := clean(what, v); err != nil {
			return s, err
		}
	}
	if strings.ContainsAny(string(in.Password), ":\n") || in.Password != nil && !strings.HasPrefix(string(in.Password), "$") && !strings.HasPrefix(string(in.Password), "!") && string(in.Password) != "*" {
		return s, invalid("password_hash: it is not a hash of /etc/shadow, such as $6$...")
	}
	return sdk.Script{
		Name: "user", Text: text("user"), Stdin: []byte(string(in.Password) + "\n"),
		Args: []string{in.Name, in.State, uid, in.Group, groups, flag(in.Append), in.Shell, string(in.Home), in.Comment,
			flag(in.System), flag(in.CreateHome), flag(in.RemoveHome)},
	}, nil
}

// ---- pkg ----

type packageIn struct {
	Name    string `quarterback:"name,required"`
	State   string `quarterback:"state,enum=present|absent|latest,default=present"`
	Version string `quarterback:"version" doc:"the version to have; \"1.2\" accepts any build of it, such as 1.2-3"`
	Update  bool   `quarterback:"update_cache" doc:"refresh the lists of packages before a change"`
}

type packageOut struct {
	Version string `quarterback:"version,known_after_apply" doc:"the version installed; empty if it is not"`
	Manager string `quarterback:"manager"`
}

var packagePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+._:~@-]*$`)

func pkgOps() []sdk.Operation {
	return []sdk.Operation{
		scripted("package", "Install, change or remove a package", func(in packageIn) (sdk.Script, error) {
			switch {
			case !packagePattern.MatchString(in.Name):
				return sdk.Script{}, invalid("name %q: it is not the name of a package", in.Name)
			case in.Version != "" && !packagePattern.MatchString(in.Version):
				return sdk.Script{}, invalid("version %q: it is not a version", in.Version)
			case in.Version != "" && in.State != "present":
				return sdk.Script{}, invalid("version is for state = \"present\"")
			}
			return sdk.Script{Name: "package", Text: text("package"), Args: []string{in.Name, in.State, in.Version, flag(in.Update)}}, nil
		}, func(o *sdk.Output) (packageOut, error) {
			return packageOut{Version: o.Get("version"), Manager: o.Get("manager")}, nil
		}),
	}
}

// ---- service ----

type serviceIn struct {
	Name    string `quarterback:"name,required"`
	State   string `quarterback:"state,enum=unchanged|started|stopped,default=unchanged"`
	Enabled *bool  `quarterback:"enabled" doc:"start it at boot (default: as it is)"`
	Reload  bool   `quarterback:"daemon_reload" doc:"read the unit again if its file changed (systemd only)"`
}

type serviceOut struct {
	Backend string `quarterback:"backend" doc:"systemd, openrc, sysv or runit"`
	Active  bool   `quarterback:"active,known_after_apply"`
	Enabled bool   `quarterback:"enabled,known_after_apply"`
}

type serviceDoIn struct {
	Name string `quarterback:"name,required"`
}

type serviceDoOut struct {
	Backend string `quarterback:"backend"`
}

var servicePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@:\\-]*$`)

func serviceName(s string) error {
	if !servicePattern.MatchString(s) || strings.Contains(s, "..") {
		return invalid("name %q: it is not the name of a service", s)
	}
	return nil
}

func serviceOps() []sdk.Operation {
	act := func(action, doc string) sdk.Operation {
		return sdk.TargetOp[serviceDoIn, serviceDoOut]{
			Name: action, Doc: doc,
			Apply: func(ctx sdk.Ctx, h sdk.Host, in serviceDoIn, _ sdk.Plan[serviceDoOut]) (serviceDoOut, error) {
				if err := serviceName(in.Name); err != nil {
					return serviceDoOut{}, err
				}
				o, err := do(ctx, h, sdk.Script{Name: "service_" + action, Text: text("change", "backend", "service_do"), Args: []string{"apply", in.Name, action}})
				if err != nil {
					return serviceDoOut{}, err
				}
				return serviceDoOut{Backend: o.Get("backend")}, nil
			},
		}
	}
	return []sdk.Operation{
		scripted("service", "Start, stop, enable or disable a service", func(in serviceIn) (sdk.Script, error) {
			state, enabled := in.State, ""
			if state == "unchanged" {
				state = ""
			}
			if in.Enabled != nil {
				enabled = strconv.FormatBool(*in.Enabled)
			}
			return sdk.Script{Name: "service", Text: text("backend", "service"), Args: []string{in.Name, state, enabled, flag(in.Reload)}}, serviceName(in.Name)
		}, func(o *sdk.Output) (serviceOut, error) {
			return serviceOut{Backend: o.Get("backend"), Active: o.Get("active") == "true", Enabled: o.Get("enabled") == "true"}, nil
		}),
		act("restart", "Restart a service; it always counts as a change"),
		act("reload", "Have a service read its configuration again; it always counts as a change"),
	}
}

// ---- conn and system ----

type none struct{}

type pingOut struct {
	User      string `quarterback:"user" doc:"who the operations run as"`
	LatencyMS int64  `quarterback:"latency_ms"`
}

func connOps() []sdk.Operation {
	return []sdk.Operation{
		query("ping", "Prove that the host can be reached and runs scriptlets", func(ctx sdk.Ctx, h sdk.Host, _ none) (pingOut, error) {
			start := time.Now()
			o, err := do(ctx, h, sdk.Script{Name: "ping", Text: "qb_emit out user \"$(id -un)\"\n"})
			if err != nil {
				return pingOut{}, err
			}
			return pingOut{User: o.Get("user"), LatencyMS: time.Since(start).Milliseconds()}, nil
		}),
	}
}

type hostnameIn struct {
	Name string `quarterback:"name,required"`
}

type rebootIn struct {
	Timeout time.Duration `quarterback:"timeout,default=10m" doc:"how long the host may take to come back"`
}

type rebootOut struct {
	Seconds int `quarterback:"seconds" doc:"how long it took"`
}

var hostnamePattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

func systemOps() []sdk.Operation {
	return []sdk.Operation{
		scripted("hostname", "Set the name of the host", func(in hostnameIn) (sdk.Script, error) {
			if !hostnamePattern.MatchString(in.Name) {
				return sdk.Script{}, invalid("name %q: it is not a host name", in.Name)
			}
			return sdk.Script{Name: "hostname", Text: text("hostname"), Args: []string{in.Name}}, nil
		}, func(*sdk.Output) (none, error) { return none{}, nil }),
		sdk.TargetOp[rebootIn, rebootOut]{
			Name: "reboot", Doc: "Restart the host and wait until it is back", RequiresBecome: true, Timeout: time.Hour, Apply: reboot,
		},
	}
}

// reboot waits for another boot ID: a host that answers may not have gone
// down yet.
func reboot(ctx sdk.Ctx, h sdk.Host, in rebootIn, _ sdk.Plan[rebootOut]) (rebootOut, error) {
	boot := func() (string, error) {
		one := ctx
		var cancel context.CancelFunc
		one.Context, cancel = context.WithTimeout(ctx.Context, 20*time.Second)
		defer cancel()
		o, err := do(one, h, sdk.Script{Name: "boot_id"})
		if err != nil {
			return "", err
		}
		return o.Get("id"), nil
	}
	start := time.Now()
	before, err := boot()
	if err != nil {
		return rebootOut{}, err
	}
	if before == "" {
		return rebootOut{}, sdk.Errorf("precondition", "the host does not say when it booted")
	}
	if _, err := do(ctx, h, sdk.Script{Name: "reboot"}); err != nil {
		return rebootOut{}, err
	}
	last := fmt.Errorf("it did not go down")
	for time.Since(start) < in.Timeout {
		select {
		case <-ctx.Done():
			return rebootOut{}, ctx.Err()
		case <-time.After(2 * time.Second):
		}
		now, err := boot()
		if err == nil && now != before {
			return rebootOut{Seconds: int(time.Since(start).Seconds())}, nil
		}
		if err != nil {
			last = err
		}
	}
	return rebootOut{}, sdk.Errorf("timeout", "the host is not back after %s: %v", in.Timeout, last)
}

// ---- facts ----

type gatherIn struct {
	Subsets []string `quarterback:"subsets,required" doc:"os, hardware, net, mounts, packages, services"`
}

type factsOut struct {
	OS       *osFacts          `quarterback:"os"`
	Hardware *hardwareFacts    `quarterback:"hardware"`
	Net      *netFacts         `quarterback:"net"`
	Mounts   []mountFacts      `quarterback:"mounts"`
	Packages map[string]string `quarterback:"packages" doc:"versions, by name"`
	Services map[string]string `quarterback:"services" doc:"started or stopped, by name"`
}

type osFacts struct {
	Family   string `quarterback:"family" doc:"debian, redhat, alpine, suse, arch, or the name of the kernel"`
	ID       string `quarterback:"id" doc:"such as ubuntu"`
	Version  string `quarterback:"version" doc:"such as 24.04"`
	Name     string `quarterback:"name"`
	Kernel   string `quarterback:"kernel"`
	Release  string `quarterback:"release" doc:"of the kernel"`
	Arch     string `quarterback:"arch"`
	Hostname string `quarterback:"hostname"`
}

type hardwareFacts struct {
	CPUs     int `quarterback:"cpus"`
	MemoryMB int `quarterback:"memory_mb"`
}

type netFacts struct {
	FQDN      string         `quarterback:"fqdn"`
	Addresses []addressFacts `quarterback:"addresses" doc:"without the loopback ones"`
}

type addressFacts struct {
	Interface string `quarterback:"interface"`
	Address   string `quarterback:"address"`
	Prefix    int    `quarterback:"prefix" doc:"0 if the host does not say"`
	Family    string `quarterback:"family" doc:"ipv4 or ipv6"`
}

type mountFacts struct {
	Path        string `quarterback:"path"`
	Device      string `quarterback:"device"`
	Type        string `quarterback:"type"`
	SizeKB      int64  `quarterback:"size_kb"`
	AvailableKB int64  `quarterback:"available_kb"`
}

type getentIn struct {
	DB  string `quarterback:"db,required,enum=passwd|group|hosts|services|protocols"`
	Key string `quarterback:"key,required"`
}

type getentOut struct {
	Found  bool     `quarterback:"found"`
	Fields []string `quarterback:"fields"`
}

var subsets = []string{"os", "hardware", "net", "mounts", "packages", "services"}

func factsOps() []sdk.Operation {
	return []sdk.Operation{
		query("gather", "Collect facts about the host", gather),
		query("getent", "Look an entry up in a system database", func(ctx sdk.Ctx, h sdk.Host, in getentIn) (getentOut, error) {
			if in.Key == "" || strings.HasPrefix(in.Key, "-") {
				return getentOut{}, invalid("key %q", in.Key)
			}
			o, err := do(ctx, h, sdk.Script{Name: "getent", Args: []string{in.DB, in.Key}})
			if err != nil {
				return getentOut{}, err
			}
			return getent(in.DB, o.Get("line")), nil
		}),
	}
}

func getent(db, line string) getentOut {
	out := getentOut{Found: line != "", Fields: []string{}}
	if !out.Found {
		return out
	}
	if db == "passwd" || db == "group" {
		out.Fields = strings.Split(line, ":")
	} else {
		out.Fields = strings.Fields(line)
	}
	return out
}

func gather(ctx sdk.Ctx, h sdk.Host, in gatherIn) (factsOut, error) {
	for _, s := range in.Subsets {
		if !slices.Contains(subsets, s) {
			return factsOut{}, invalid("subsets: unknown subset %q (%s)", s, strings.Join(subsets, ", "))
		}
	}
	o, err := do(ctx, h, sdk.Script{Name: "facts", Args: in.Subsets})
	if err != nil {
		return factsOut{}, err
	}
	return facts(in.Subsets, o.Get), nil
}

// facts reads the answers of the scriptlet; what a host words oddly is left
// out.
func facts(want []string, get func(string) string) factsOut {
	var out factsOut
	for _, s := range want {
		switch s {
		case "os":
			out.OS = osOf(get("uname"), get("os_release"))
		case "hardware":
			kb, _ := strconv.Atoi(get("memory_kb"))
			cpus, _ := strconv.Atoi(get("cpus"))
			out.Hardware = &hardwareFacts{CPUs: cpus, MemoryMB: kb / 1024}
		case "net":
			out.Net = &netFacts{FQDN: get("fqdn"), Addresses: addresses(get("addresses"))}
		case "mounts":
			out.Mounts = mounts(get("df"), get("mounts"))
		case "packages":
			out.Packages = pairs(get("packages"))
		case "services":
			out.Services = pairs(get("services"))
		}
	}
	return out
}

func osOf(uname, release string) *osFacts {
	u := append(strings.Split(uname, "\n"), "", "", "", "")
	f := &osFacts{Kernel: u[0], Release: u[1], Arch: u[2], Hostname: u[3], Name: u[0], ID: strings.ToLower(u[0])}
	like := ""
	for l := range strings.SplitSeq(release, "\n") {
		k, v, _ := strings.Cut(l, "=")
		v = strings.Trim(v, `"'`)
		switch k {
		case "ID":
			f.ID = v
		case "ID_LIKE":
			like = v
		case "VERSION_ID":
			f.Version = v
		case "PRETTY_NAME":
			f.Name = v
		}
	}
	families := map[string]string{"debian": "debian", "ubuntu": "debian", "rhel": "redhat", "fedora": "redhat", "centos": "redhat",
		"alpine": "alpine", "suse": "suse", "opensuse": "suse", "sles": "suse", "arch": "arch"}
	f.Family = strings.ToLower(f.Kernel)
	for _, id := range append([]string{f.ID}, strings.Fields(like)...) {
		if fam, ok := families[id]; ok {
			f.Family = fam
			break
		}
	}
	return f
}

// addresses reads "ip -o addr": INDEX: INTERFACE FAMILY ADDRESS/PREFIX ...
func addresses(s string) []addressFacts {
	out := []addressFacts{}
	for l := range strings.SplitSeq(s, "\n") {
		w := strings.Fields(l)
		if len(w) < 4 {
			continue
		}
		a := addressFacts{Interface: strings.TrimSuffix(w[1], ":"), Address: w[3]}
		if p, err := netip.ParsePrefix(w[3]); err == nil {
			a.Address, a.Prefix = p.Addr().String(), p.Bits()
		}
		ip, err := netip.ParseAddr(a.Address)
		if err != nil || ip.IsLoopback() {
			continue
		}
		a.Family = "ipv6"
		if ip.Is4() {
			a.Family = "ipv4"
		}
		out = append(out, a)
	}
	return out
}

// mounts reads "df -kP" and, for the types, /proc/mounts.
func mounts(df, proc string) []mountFacts {
	types := map[string]string{}
	for l := range strings.SplitSeq(proc, "\n") {
		if w := strings.Fields(l); len(w) > 2 {
			types[strings.ReplaceAll(w[1], `\040`, " ")] = w[2]
		}
	}
	out := []mountFacts{}
	for i, l := range strings.Split(df, "\n") {
		w := strings.Fields(l)
		if i == 0 || len(w) < 6 {
			continue
		}
		size, err1 := strconv.ParseInt(w[1], 10, 64)
		free, err2 := strconv.ParseInt(w[3], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		p := strings.Join(w[5:], " ")
		out = append(out, mountFacts{Path: p, Device: w[0], Type: types[p], SizeKB: size, AvailableKB: free})
	}
	return out
}

func pairs(s string) map[string]string {
	out := map[string]string{}
	for l := range strings.SplitSeq(s, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), " "); ok {
			out[k] = v
		}
	}
	return out
}
