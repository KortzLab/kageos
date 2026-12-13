// Command kage is the KageOS command line tool for status checks and recovery.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/KortzLab/kageos/internal/config"
	"github.com/KortzLab/kageos/internal/version"
)

const usage = `usage: kage [-config path] <command> [arguments]

commands:
  status                  show whether kaged is running and healthy
  setup-link [-host h]    print a new one-time setup link, before the first account exists
  reset-password <user>   set a new password for a panel account
  reset-2fa <user>        replace a panel account's authenticator and recovery codes
  accounts                list the panel accounts
  set-linux-user <account> <linux user>
                          change the Linux user an account's terminals and files run as
  set-role <account> <admin|operator|viewer>
                          change an account's role
  logs [journalctl args]  follow the kaged log
  update                  install the latest release
  uninstall [-yes]        remove KageOS, leaving everything it configured in place
  version                 print the version
  help                    show this list
`

// cli is the environment a command runs in; tests replace its parts.
type cli struct {
	in         io.Reader
	out, err   io.Writer
	configPath string
	// password reads a password without echo; nil when stdin is not a
	// terminal, in which case it is read as a line from in.
	password func(prompt string) (string, error)
}

func main() {
	c := cli{in: os.Stdin, out: os.Stdout, err: os.Stderr}
	if term.IsTerminal(int(os.Stdin.Fd())) {
		c.password = func(prompt string) (string, error) {
			fmt.Fprint(os.Stderr, prompt)
			b, err := term.ReadPassword(int(os.Stdin.Fd()))
			fmt.Fprintln(os.Stderr)
			return string(b), err
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := c.run(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}

// commands lists kage's commands, for accepting them written as flags.
var commands = map[string]bool{
	"status": true, "setup-link": true, "reset-password": true, "reset-2fa": true,
	"logs": true, "update": true, "uninstall": true, "version": true, "help": true,
	"accounts": true, "set-linux-user": true, "set-role": true,
}

// commandFlags accepts a command written as a flag, such as "kage --update"
// or "kage -h", by turning it into the command: other tools spell these
// as flags, and the installer's own options do too.
func commandFlags(args []string) []string {
	out := slices.Clone(args)
	for i, a := range out {
		if a == "-config" || a == "--config" {
			continue // its value follows; the loop moves on to it next
		}
		if i > 0 && (out[i-1] == "-config" || out[i-1] == "--config") {
			continue
		}
		if !strings.HasPrefix(a, "-") {
			break // the command; what follows is its own arguments
		}
		name := strings.TrimLeft(a, "-")
		if name == "h" {
			name = "help"
		}
		if commands[name] {
			out[i] = name
			break
		}
	}
	return out
}

// errUsage asks for the usage text and exit status 2.
var errUsage = errors.New("usage")

func (c *cli) run(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("kage", flag.ContinueOnError)
	fs.SetOutput(c.err)
	fs.Usage = func() { c.eprintf("%s", usage) }
	fs.StringVar(&c.configPath, "config", config.DefaultPath, "path to the configuration file")
	if fs.Parse(commandFlags(args)) != nil {
		return 2
	}
	if fs.NArg() == 0 {
		c.eprintf("%s", usage)
		return 2
	}
	cmd, rest := fs.Arg(0), fs.Args()[1:]

	var err error
	switch cmd {
	case "help":
		c.printf("%s", usage)
	case "version":
		c.println("kage", version.Get())
	case "status":
		err = c.status(ctx)
	case "setup-link":
		err = c.setupLink(ctx, rest)
	case "reset-password":
		err = c.resetPassword(ctx, rest)
	case "reset-2fa":
		err = c.resetSecondFactor(ctx, rest)
	case "accounts":
		err = c.listAccounts(ctx, rest)
	case "set-linux-user":
		err = c.setLinuxUser(ctx, rest)
	case "set-role":
		err = c.setRole(ctx, rest)
	case "logs":
		err = c.logs(rest)
	case "update":
		err = c.update(ctx)
	case "uninstall":
		err = c.uninstall(ctx, rest)
	default:
		err = errUsage
	}
	switch {
	case errors.Is(err, errUsage):
		c.eprintf("%s", usage)
		return 2
	case err != nil:
		c.eprintln("kage:", err)
		return 1
	}
	return 0
}

// Output goes to a terminal or a pipe; if writing it fails there is no one
// left to tell, so the errors are dropped here, once.
func (c *cli) printf(format string, args ...any) { _, _ = fmt.Fprintf(c.out, format, args...) }
func (c *cli) println(args ...any)               { _, _ = fmt.Fprintln(c.out, args...) }
func (c *cli) eprintf(format string, args ...any) {
	_, _ = fmt.Fprintf(c.err, format, args...)
}
func (c *cli) eprintln(args ...any) { _, _ = fmt.Fprintln(c.err, args...) }

func requireRoot() error {
	if os.Geteuid() != 0 {
		return errors.New("run this as root, for example with sudo")
	}
	return nil
}

// timeout bounds commands that talk to the database or the network.
const timeout = 30 * time.Second
