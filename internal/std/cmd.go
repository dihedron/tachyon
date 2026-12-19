package std

import (
	"os"
	"slices"

	"github.com/dihedron/quarterback/pkg/sdk"
)

// maxLocal caps a file of the controller that is read into memory.
const maxLocal = 16 << 20

type runIn struct {
	Argv      []string              `quarterback:"argv,required" doc:"the command and its arguments, run without a shell"`
	Dir       sdk.Path              `quarterback:"dir" doc:"directory to run it in"`
	Stdin     []byte                `quarterback:"stdin" doc:"what the command reads on its standard input"`
	Env       map[string]string     `quarterback:"env" doc:"environment variables"`
	SecretEnv map[string]sdk.Secret `quarterback:"secret_env" doc:"environment variables that are secrets"`
	OK        []int                 `quarterback:"ok_codes" doc:"exit codes that are a success (default: 0)"`
}

type shIn struct {
	Script      string                `quarterback:"script,required" doc:"the script; it stops at the first error, and has qblib"`
	Args        []string              `quarterback:"args" doc:"its arguments"`
	Interpreter string                `quarterback:"interpreter,enum=sh|bash,default=sh"`
	Dir         sdk.Path              `quarterback:"dir" doc:"directory to run it in"`
	Stdin       []byte                `quarterback:"stdin" doc:"what the script reads on its standard input"`
	Env         map[string]string     `quarterback:"env" doc:"environment variables"`
	SecretEnv   map[string]sdk.Secret `quarterback:"secret_env" doc:"environment variables that are secrets"`
	OK          []int                 `quarterback:"ok_codes" doc:"exit codes that are a success (default: 0)"`
}

type scriptIn struct {
	Src         string                `quarterback:"src,required" doc:"the script, a file of the project; it is not copied to the host"`
	Args        []string              `quarterback:"args" doc:"its arguments"`
	Interpreter string                `quarterback:"interpreter,enum=sh|bash,default=sh"`
	Dir         sdk.Path              `quarterback:"dir" doc:"directory to run it in"`
	Stdin       []byte                `quarterback:"stdin" doc:"what the script reads on its standard input"`
	Env         map[string]string     `quarterback:"env" doc:"environment variables"`
	SecretEnv   map[string]sdk.Secret `quarterback:"secret_env" doc:"environment variables that are secrets"`
	OK          []int                 `quarterback:"ok_codes" doc:"exit codes that are a success (default: 0)"`
}

type queryIn struct {
	Script string   `quarterback:"script,required" doc:"a script that only looks: it runs in check mode too"`
	Args   []string `quarterback:"args" doc:"its arguments"`
	OK     []int    `quarterback:"ok_codes" doc:"exit codes that are a success (default: 0)"`
}

type ensureIn struct {
	Check  string   `quarterback:"check,required" doc:"a script that only looks, and exits with 0 if there is nothing to do"`
	Script string   `quarterback:"script,required" doc:"the script that makes the change; check must succeed after it"`
	Args   []string `quarterback:"args" doc:"the arguments of both"`
}

type rawIn struct {
	Line string `quarterback:"line,required" doc:"a command line for the login shell, without qblib or _become"`
	OK   []int  `quarterback:"ok_codes" doc:"exit codes that are a success (default: 0)"`
}

type runOut struct {
	ExitCode int    `quarterback:"exit_code"`
	Stdout   string `quarterback:"stdout"`
	Stderr   string `quarterback:"stderr"`
}

func cmdOps(e Env) []sdk.Operation {
	return []sdk.Operation{
		sdk.TargetOp[runIn, runOut]{
			Name: "run", Doc: "Run a command; it always counts as a change",
			Apply: func(ctx sdk.Ctx, h sdk.Host, in runIn, _ sdk.Plan[runOut]) (runOut, error) {
				if len(in.Argv) == 0 || in.Argv[0] == "" {
					return runOut{}, invalid("argv: no command")
				}
				return command(ctx, h, in.Argv[0], in.OK, sdk.Script{
					Name: "cmd_run", Text: text("cmd_run"), Args: append([]string{string(in.Dir)}, in.Argv...),
					Stdin: in.Stdin, Env: environment(in.Env, in.SecretEnv),
				})
			},
		},
		sdk.TargetOp[shIn, runOut]{
			Name: "sh", Doc: "Run a shell script; it always counts as a change",
			Apply: func(ctx sdk.Ctx, h sdk.Host, in shIn, _ sdk.Plan[runOut]) (runOut, error) {
				return shell(ctx, h, "script", in)
			},
		},
		sdk.TargetOp[scriptIn, runOut]{
			Name: "script", Doc: "Run a shell script of the project; it always counts as a change",
			Apply: func(ctx sdk.Ctx, h sdk.Host, in scriptIn, _ sdk.Plan[runOut]) (runOut, error) {
				b, err := readLocal(e.local(in.Src))
				if err != nil {
					return runOut{}, err
				}
				return shell(ctx, h, in.Src, shIn{Script: string(b), Args: in.Args, Interpreter: in.Interpreter, Dir: in.Dir,
					Stdin: in.Stdin, Env: in.Env, SecretEnv: in.SecretEnv, OK: in.OK})
			},
		},
		query("query", "Run a shell script that only looks; it never counts as a change", func(ctx sdk.Ctx, h sdk.Host, in queryIn) (runOut, error) {
			return shell(ctx, h, "script", shIn{Script: in.Script, Args: in.Args, OK: in.OK})
		}),
		planned("ensure", "Run a shell script if another one says it is needed, and check again after it", ensure),
		sdk.TargetOp[rawIn, runOut]{
			Name: "raw", Doc: "Run a command line as it is, for a host without a working sh; it always counts as a change",
			Apply: func(ctx sdk.Ctx, h sdk.Host, in rawIn, _ sdk.Plan[runOut]) (runOut, error) {
				return command(ctx, h, "raw", in.OK, sdk.Script{Name: "cmd_raw", Text: in.Line, Interpreter: "raw"})
			},
		},
	}
}

// ensure makes a script idempotent: check decides, before and after.
func ensure(ctx sdk.Ctx, h sdk.Host, in ensureIn) (p sdk.Plan[none], _ func(*none) error, err error) {
	check := func() (*sdk.Output, error) {
		return h.Exec(ctx, sdk.Script{Name: "cmd_check", Text: text("cmd_sh") + in.Check, Args: append([]string{""}, in.Args...)})
	}
	o, err := check()
	if err != nil {
		return p, nil, err
	}
	p.Changed = o.ExitCode != 0
	return p, func(*none) error {
		if _, err := shell(ctx, h, "script", shIn{Script: in.Script, Args: in.Args}); err != nil {
			return err
		}
		o, err := check()
		if err == nil && o.Err() != nil {
			err = prefixed("check, after the script", o.Err())
		}
		return err
	}, nil
}

func readLocal(path string) ([]byte, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, sdk.Errorf("local_file", "%v", err)
	}
	if fi.Size() > maxLocal {
		return nil, sdk.Errorf("local_file", "%s: larger than %d bytes", path, maxLocal)
	}
	b, err := os.ReadFile(path) //nolint:gosec // the play names its files
	if err != nil {
		return nil, sdk.Errorf("local_file", "%v", err)
	}
	return b, nil
}

func shell(ctx sdk.Ctx, h sdk.Host, what string, in shIn) (runOut, error) {
	return command(ctx, h, what, in.OK, sdk.Script{
		Name: "cmd_sh", Text: text("cmd_sh") + in.Script, Args: append([]string{string(in.Dir)}, in.Args...),
		Interpreter: in.Interpreter, Stdin: in.Stdin, Env: environment(in.Env, in.SecretEnv),
	})
}

func environment(plain map[string]string, secrets map[string]sdk.Secret) map[string]string {
	out := map[string]string{}
	for k, v := range plain {
		out[k] = v
	}
	for k, v := range secrets {
		out[k] = string(v)
	}
	return out
}

// command runs what the play asks for and judges its exit code.
func command(ctx sdk.Ctx, h sdk.Host, what string, ok []int, s sdk.Script) (runOut, error) {
	r, err := h.Exec(ctx, s)
	if err != nil {
		return runOut{}, err
	}
	if len(ok) == 0 {
		ok = []int{0}
	}
	if slices.Contains(ok, r.ExitCode) {
		return runOut{ExitCode: r.ExitCode, Stdout: string(r.Stdout), Stderr: string(r.Stderr)}, nil
	}
	err = r.Err()
	if err == nil { // 0, and not among the codes wanted
		err = sdk.Errorf("exit_code", "exit code 0")
	}
	return runOut{}, prefixed(what, err)
}

// prefixed puts what in front of an error, and keeps its kind.
func prefixed(what string, err error) error {
	kind := "error"
	if e, ok := err.(*sdk.Error); ok { //nolint:errorlint // made by sdk.Errorf, unwrapped
		kind = e.Kind
	}
	return sdk.Errorf(kind, "%s: %v", what, err)
}
