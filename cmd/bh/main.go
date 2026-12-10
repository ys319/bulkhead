// Command bh manages bulkhead environments.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/ys319/bulkhead/internal/config"
	"github.com/ys319/bulkhead/internal/engine"
	"github.com/ys319/bulkhead/internal/image"
	"github.com/ys319/bulkhead/internal/ops"
	"github.com/ys319/bulkhead/internal/tui"
	"github.com/ys319/bulkhead/internal/vault"
)

// version is set at release time with -ldflags "-X main.version=...".
var version = "0.0.0-dev"

// commit is set the same way (-X main.commit=...) by builds that have no
// git checkout for the go command to read the commit from: the Nix package.
var commit = ""

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	a := &app{
		stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr,
		getenv: os.Getenv, goos: runtime.GOOS, program: filepath.Base(os.Args[0]),
		dial: dialEngine, ssh: systemSSH, tunnel: systemTunnel, builder: engine.CLIBuilder{},
		tool: runTool, lookPath: exec.LookPath, isTerminal: stdinIsTerminal, rawTerminal: rawTerminal, fullScreen: tui.Run,
		osVault: func(prefix string) vault.Store { return vault.OS{Prefix: prefix} }, probeVault: vault.Probe,
		httpClient: newHTTPClient(), openURL: openInBrowser, readSecret: readHiddenLine, now: time.Now,
	}
	os.Exit(a.run(ctx, os.Args[1:]))
}

// dockerEngine is what the commands need from the Docker Engine.
type dockerEngine interface {
	ops.Engine
	image.Exister
	VolumeExists(ctx context.Context, name string) (bool, error)
	SocketGID(ctx context.Context, image string) (int, error)
	TagImage(ctx context.Context, source, target string) error
	CDIDevices(ctx context.Context) (devices []string, known bool, err error)
	DeviceGIDs(ctx context.Context, image string, devices []string) ([]int, error)
	Logs(ctx context.Context, id string, opts engine.LogOptions, out io.Writer) error
	Exec(ctx context.Context, id string, spec engine.ExecSpec, streams engine.Streams) (int, error)
	Watch(ctx context.Context, label string) (changes <-chan struct{}, done <-chan error)
	VolumeSizes(ctx context.Context) (map[string]int64, error)
	WriteVolume(ctx context.Context, job engine.VolumeJob, input []byte) error
	ReadVolume(ctx context.Context, job engine.VolumeTar, out io.Writer) error
	ReplaceVolume(ctx context.Context, job engine.VolumeTar, in io.Reader) error
	RestoreFromImage(ctx context.Context, job engine.VolumeTar, paths []string) error
	RunInVolume(ctx context.Context, job engine.VolumeJob) error
	Describe(ctx context.Context, name string) (*engine.Description, error)
	Info(ctx context.Context) (engine.Info, error)
}

// app is one invocation of bh with its surroundings, so that tests can
// replace them.
type app struct {
	stdin          io.Reader
	stdout, stderr io.Writer
	getenv         func(string) string
	goos           string
	// program is the name bh was started under ("bh", or the name of the
	// file it was downloaded as).
	program string

	// dial connects to the engine; the returned function disconnects.
	dial func(getenv func(string) string) (dockerEngine, func(), error)
	// ssh runs the ssh client on the terminal and returns its exit code.
	ssh func(args []string) (int, error)
	// tunnel runs the ssh client for a connection that only carries ports:
	// nothing is typed into it, what it says goes to output, and it is
	// stopped when ctx ends.
	tunnel  func(ctx context.Context, args []string, output io.Writer) (int, error)
	builder image.Builder
	// tool runs a program of the host (code, ssh-keygen) and returns its output.
	tool func(name string, args []string) (string, error)
	// lookPath finds a program in PATH.
	lookPath func(name string) (string, error)
	// isTerminal: stdin is somebody typing.
	isTerminal func() bool
	// rawTerminal hands the terminal to a program running elsewhere: keys
	// go through unprocessed until restore is called. size reports the
	// terminal's size.
	rawTerminal func() (restore func(), size func() (height, width uint), err error)
	// osVault is the credential store of the operating system, for the
	// values filed under the prefix; probeVault reports whether it can be
	// used on this machine.
	osVault    func(prefix string) vault.Store
	probeVault func(prefix string) error
	// fullScreen shows the interface of bh without arguments (tui.Run).
	fullScreen func(ctx context.Context, backend tui.Backend) error

	// httpClient reaches the services tokens come from (GitHub's API).
	httpClient *http.Client
	// openURL shows a page in the user's browser.
	openURL func(url string) error
	// readSecret prompts on the terminal and reads a line without showing it.
	readSecret func(prompt string) (string, error)
	// now is the clock.
	now func() time.Time
}

// usageError is a wrong invocation: exit code 2, no "bh:" prefix games.
type usageError struct{ message string }

func (e usageError) Error() string { return e.message }

func usagef(format string, args ...any) error {
	return usageError{fmt.Sprintf(format, args...)}
}

// exitCode is a command that already said what it had to say (ssh passes
// the remote command's status through).
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

const usageText = `usage: bh [command] [arguments]

  (none)              the full-screen interface (everything below, in menus)
  create <name> [--from <env>] [--port N] [--publish] [--restart unless-stopped|no]
                      define a new environment (start it with up); --from
                      copies the settings and dev.Dockerfile of another one
  configure <env> [flags]
                      change settings (bh configure for the flags)
  rename <env> <new-name>
  up <env>            start the environment, creating what is missing
  down <env> | --all  stop it; containers and data stay
  restart <env> [--rebuild [--pull] [--no-cache]]
                      stop, recreate both containers, start; --rebuild
                      builds the image again first
  list                all environments and their state
  status <env>        one environment in detail
  ssh <env> [command] open a shell in the environment, or run a command
  open <env> [--in vscode|claude]
                      open it in VS Code, or (--in claude) hand it to the
                      Claude desktop app as an SSH session to confirm there
  forward run | save | on | off | remove | list
                      carry ports between this machine and an environment,
                      either way, while it runs: bh forward run web 3000
                      host:8000 (bh forward for details)
  key show | list | add | rename | remove | attach | detach
                      this machine's key, and other keys that may log in
                      (bh key for details)
  remote add | configure | remove
                      environments that run on another machine
                      (bh remote for details)
  logs <env> [--tail N] [--no-follow]
                      the output of both containers (follows; Ctrl-C ends)
  init <env>          run init.sh in the running environment now
  gc <env>            collect the garbage of the nix store in the running
                      environment now: old profile generations and what
                      nothing refers to. It also happens when an environment
                      starts and the last collection is over a week old
  root-shell <env>    a root shell in the running environment (full
                      privileges, for troubleshooting)
  gpu list            the CDI devices the Docker engine offers
  settings [--shm-size <size>]
                      what holds for all environments of this machine: how
                      much /dev/shm holds (8g unless set). Without a flag,
                      prints the settings (bh settings --help for details)
  var list | set | unset
                      environment variables of an environment that are no
                      secret (bh var for details)
  secret list | set | remove | store
                      secret values of yours an environment gets as variables;
                      where this machine keeps them (bh secret for details)
  token list | set | refresh | remove
                      credentials a service issues for an environment: GitHub,
                      Hugging Face (bh token for details)
  path [<env>]        print the configuration directory (of an environment)
  snapshot create | list | remove
                      the data of a stopped environment (workspace and home)
                      in one file (bh snapshot for details)
  rollback <env> <snapshot | latest | file> [--only workspace|home]
                      put a snapshot's data back; what is there now is kept
                      in a snapshot first (--no-snapshot: is deleted)
  export <env> [<file or directory>]
                      write a snapshot to a place of your choosing
  import <file> [<name>]
                      make a new environment from a snapshot file
  archive <env> [--yes]
                      take a snapshot, then remove containers and volumes;
                      the environment stays in the list
  unarchive <env>     bring an archived environment back
  reset <env> [--home [--no-snapshot]] [--yes]
                      take the tools back to the image: the nix store and
                      caches go, init.sh installs again; --home also deletes
                      the home directory (into a snapshot first). The
                      workspace is always kept
  destroy <env> [--yes]
                      remove the environment and its data
  migrate [<name>]    take over an environment of the TypeScript version,
                      one at a time; without a name, list them
                      (--undo <name> hands one back; volumes are never removed)
  version             the build, and the Docker Engine bh talks to
  doctor [<env>]      check this machine's setup and, on the containers as
                      they are, the boundary of every environment (or of one)
  completion zsh|bash|powershell
                      print a completion script for the shell (bh completion
                      <shell> says how to load it)

  One command's part of this: bh help <command>, or bh <command> --help.
  Commands ask for nothing that was left out. Choosing is done with the
  Tab completion of the shell (bh completion), or in the full-screen
  UI that bh without arguments opens.
`

func (a *app) run(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return a.finish(a.interactive(ctx))
	}
	commands := map[string]func(context.Context, []string) error{
		"create":     a.create,
		"configure":  a.configure,
		"rename":     a.rename,
		"up":         a.up,
		"down":       a.down,
		"restart":    a.restart,
		"list":       a.list,
		"status":     a.status,
		"ssh":        a.sshInto,
		"open":       a.open,
		"forward":    a.forward,
		"key":        a.key,
		"remote":     a.remote,
		"logs":       a.logs,
		"init":       a.initRun,
		"gc":         a.gc,
		"root-shell": a.rootShell,
		"gpu":        a.gpu,
		"settings":   a.settings,
		"path":       a.path,
		"reset":      a.reset,
		"snapshot":   a.snapshot,
		"rollback":   a.rollback,
		"export":     a.export,
		"import":     a.importCommand,
		"archive":    a.archive,
		"unarchive":  a.unarchive,
		"destroy":    a.destroy,
		"migrate":    a.migrate,
		"version":    a.version,
		"var":        a.variable,
		"secret":     a.secret,
		"token":      a.token,
		"doctor":     a.doctor,
		"completion": a.completion,
		// For the completion scripts; not in the usage text.
		"__complete": a.completeLine,
	}
	name := args[0]
	switch name {
	case "help", "--help", "-h":
		if name != "help" || len(args) == 1 {
			fmt.Fprint(a.stdout, usageText)
			return 0
		}
		// bh help <command>: that command's part.
		text, has := commandHelp(args[1])
		if !has {
			fmt.Fprintf(a.stderr, "bh: unknown command %q\n\n%s", args[1], usageText)
			return 2
		}
		fmt.Fprint(a.stdout, text)
		return 0
	case "--version", "-V":
		name = "version"
	}
	command, known := commands[name]
	if !known {
		fmt.Fprintf(a.stderr, "bh: unknown command %q\n\n%s", name, usageText)
		return 2
	}
	if helpWanted(name, args[1:]) {
		if text, has := commandHelp(name); has {
			fmt.Fprint(a.stdout, text)
			return 0
		}
	}

	// A command is taken at its word and asks for nothing it was not
	// given: choosing is what the shell completion and the full-screen
	// interface (bh without arguments) are for.
	err := command(ctx, args[1:])
	if errors.Is(err, errHelpAsked) {
		if text, has := commandHelp(name); has {
			fmt.Fprint(a.stdout, text)
			return 0
		}
	}
	return a.finish(err)
}

// finish turns the way a command ended into the exit status, saying what
// went wrong.
func (a *app) finish(err error) int {
	var usage usageError
	var code exitCode
	switch {
	case err == nil:
		return 0
	case errors.As(err, &code):
		return int(code)
	case errors.As(err, &usage):
		fmt.Fprintf(a.stderr, "bh: %v\n", err)
		return 2
	default:
		fmt.Fprintf(a.stderr, "bh: %v\n", err)
		return 1
	}
}

// store is the configuration directory this invocation works on.
func (a *app) store() (config.Store, error) {
	dir, err := config.Dir(a.goos, a.getenv)
	if err != nil {
		return config.Store{}, fmt.Errorf("cannot locate the configuration directory: %w", err)
	}
	return config.Store{Dir: dir}, nil
}

func resolveEndpoint(getenv func(string) string) (engine.Endpoint, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return engine.Endpoint{}, err
	}
	return engine.ResolveEndpoint(getenv, home)
}

func dialEngine(getenv func(string) string) (dockerEngine, func(), error) {
	endpoint, err := resolveEndpoint(getenv)
	if err != nil {
		return nil, nil, err
	}
	client, err := engine.Connect(endpoint)
	if err != nil {
		return nil, nil, err
	}
	return client, func() { client.Close() }, nil
}

// systemSSH runs the user's ssh client, so that everything in their
// ~/.ssh/config keeps applying.
func systemSSH(args []string) (int, error) {
	command := exec.Command("ssh", args...)
	command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := command.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case errors.As(err, &exit):
		return exit.ExitCode(), nil
	case errors.Is(err, exec.ErrNotFound):
		return 0, errors.New("the ssh client was not found in PATH")
	default:
		return 0, err
	}
}

// systemTunnel runs the ssh client until it ends, or until ctx does: then
// it is stopped, so that no forward outlives the bh that opened it.
func systemTunnel(ctx context.Context, args []string, output io.Writer) (int, error) {
	command := exec.CommandContext(ctx, "ssh", args...)
	command.Stdout, command.Stderr = output, output
	// Asked to end first; killed if it has not after a moment. Windows has
	// no way to ask.
	command.Cancel = func() error {
		if runtime.GOOS == "windows" {
			return command.Process.Kill()
		}
		return command.Process.Signal(os.Interrupt)
	}
	command.WaitDelay = 3 * time.Second
	err := command.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case ctx.Err() != nil:
		return 0, nil // stopped by us
	case errors.As(err, &exit):
		return exit.ExitCode(), nil
	case errors.Is(err, exec.ErrNotFound):
		return 0, errors.New("the ssh client was not found in PATH")
	default:
		return 0, err
	}
}

// version prints the bh build and which engine bh would talk to, and
// whether it answers.
func (a *app) version(ctx context.Context, args []string) error {
	if len(args) > 0 {
		return usagef("version takes no arguments")
	}
	fmt.Fprintf(a.stdout, "bh %s (%s, %s/%s)\n", version, revision(), runtime.GOOS, runtime.GOARCH)

	endpoint, err := resolveEndpoint(a.getenv)
	if err != nil {
		return err
	}
	client, err := engine.Connect(endpoint)
	if err != nil {
		return err
	}
	defer client.Close()
	fmt.Fprintf(a.stdout, "engine: %s (from %s)\n", client.Host(), source(endpoint))

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	info, err := client.Info(ctx)
	if err != nil {
		return fmt.Errorf("engine not reachable: %w", err)
	}
	fmt.Fprintf(a.stdout, "  server %s, api %s, %s/%s, builder %s\n",
		info.Version, info.APIVersion, info.OS, info.Arch, info.Builder)
	return nil
}

func source(endpoint engine.Endpoint) string {
	switch endpoint.Source {
	case engine.SourceContext:
		return fmt.Sprintf("docker context %q", endpoint.Context)
	case engine.SourceHostEnv:
		return "DOCKER_HOST"
	default:
		return "the platform default"
	}
}

// revision is the commit the binary was built from: as recorded by the go
// command, or as the build said (commit) where there was no git checkout
// to read it from. "unknown" when neither is known.
func revision() string {
	if commit != "" {
		return commit
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	rev, dirty := "", false
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			rev = setting.Value
		case "vcs.modified":
			dirty = setting.Value == "true"
		}
	}
	if rev == "" {
		return "unknown"
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if dirty {
		rev += "+dirty"
	}
	return rev
}
