package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/KortzLab/kageos/internal/audit"
	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/config"
	"github.com/KortzLab/kageos/internal/secrets"
	"github.com/KortzLab/kageos/internal/store"
	"github.com/KortzLab/kageos/internal/sysusers"
)

// openAuth opens kaged's database directly. SQLite allows this while kaged
// runs; the changes take effect for kaged at once.
func (c *cli) openAuth(ctx context.Context) (*auth.Service, config.Config, func(), error) {
	svc, cfg, _, done, err := c.openDB(ctx)
	return svc, cfg, done, err
}

// openDB is openAuth that also returns the audit log.
func (c *cli) openDB(ctx context.Context) (*auth.Service, config.Config, *audit.Log, func(), error) {
	if err := requireRoot(); err != nil {
		return nil, config.Config{}, nil, nil, err
	}
	cfg, err := config.Load(c.configPath, os.Getenv)
	if err != nil {
		return nil, cfg, nil, nil, err
	}
	db, err := store.Open(ctx, filepath.Join(cfg.DataDir, "kageos.db"))
	if err != nil {
		return nil, cfg, nil, nil, err
	}
	if err := store.Migrate(ctx, db, store.Schema); err != nil {
		_ = db.Close()
		return nil, cfg, nil, nil, err
	}
	box, err := secrets.Load(filepath.Join(cfg.DataDir, "secret.key"))
	if err != nil {
		_ = db.Close()
		return nil, cfg, nil, nil, err
	}
	hostname, _ := os.Hostname()
	svc := auth.New(auth.Options{
		DB: db, Box: box, Hostname: hostname,
		Log:             slog.New(slog.NewTextHandler(io.Discard, nil)),
		IdleTimeout:     cfg.Session.IdleTimeout.Duration,
		AbsoluteTimeout: cfg.Session.AbsoluteTimeout.Duration,
		LinuxUsers:      sysusers.Mappable,
	})
	return svc, cfg, audit.New(db, slog.New(slog.NewTextHandler(io.Discard, nil)), nil), func() { _ = db.Close() }, nil
}

// setupLink prints a new one-time setup link. kaged prints one when it
// starts; this replaces it, for the installer and for a link that expired.
func (c *cli) setupLink(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("setup-link", flag.ContinueOnError)
	fs.SetOutput(c.err)
	host := fs.String("host", "", "host name or address to put in the link")
	if fs.Parse(args) != nil || fs.NArg() != 0 {
		return errUsage
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	svc, cfg, done, err := c.openAuth(ctx)
	if err != nil {
		return err
	}
	defer done()
	token, err := svc.PrepareSetup(ctx)
	if err != nil {
		return err
	}
	_, port, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return err
	}
	if *host == "" {
		var public bool
		*host, public = guessAddress(interfaceAddrs())
		if !public {
			c.eprintf(`Note: %s is not a public address, so the link only works from inside
the server's own network. If the server is reached over the internet, as
cloud servers behind NAT are, run: sudo kage setup-link -host <public address or domain>
`, *host)
		}
	}
	base := "https://" + net.JoinHostPort(*host, port)
	if token == "" {
		c.printf("Setup is complete. Sign in at %s\n", base)
		return nil
	}
	c.printf("%s/setup#%s\n", base, token)
	return nil
}

func (c *cli) readPassword(prompt string, lines *bufio.Reader) (string, error) {
	if c.password != nil {
		return c.password(prompt)
	}
	line, err := lines.ReadString('\n')
	if err != nil && (line == "" || !errors.Is(err, io.EOF)) {
		return "", errors.New("no password given on standard input")
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func (c *cli) resetPassword(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errUsage
	}
	lines := bufio.NewReader(c.in)
	password, err := c.readPassword("New password: ", lines)
	if err != nil {
		return err
	}
	if c.password != nil {
		again, err := c.readPassword("Repeat it: ", lines)
		if err != nil {
			return err
		}
		if again != password {
			return errors.New("the passwords do not match")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	svc, _, log, done, err := c.openDB(ctx)
	if err != nil {
		return err
	}
	defer done()
	err = svc.ResetPassword(ctx, args[0], password)
	recordCLI(ctx, log, "reset password", args[0], err)
	if err != nil {
		return accountError(err, args[0])
	}
	c.printf("The password of %s was changed and all of its sessions were ended.\n", args[0])
	return nil
}

func (c *cli) resetSecondFactor(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errUsage
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	svc, _, log, done, err := c.openDB(ctx)
	if err != nil {
		return err
	}
	defer done()
	r, err := svc.ResetSecondFactor(ctx, args[0])
	recordCLI(ctx, log, "reset two-factor authentication", args[0], err)
	if err != nil {
		return accountError(err, args[0])
	}
	c.printf(`The authenticator of %s was replaced and all of its sessions were ended.

Add this key to an authenticator app:

  %s

or open this link on the phone that has the app:

  %s

New recovery codes, each usable once. Store them somewhere safe; they are
not shown again:

`, args[0], groupKey(r.TOTPSecret), r.TOTPURL)
	for _, code := range r.RecoveryCodes {
		c.printf("  %s\n", code)
	}
	return nil
}

func groupKey(secret string) string {
	var groups []string
	for i := 0; i < len(secret); i += 4 {
		groups = append(groups, secret[i:min(i+4, len(secret))])
	}
	return strings.Join(groups, " ")
}

func accountError(err error, username string) error {
	var verr *auth.ValidationError
	switch {
	case errors.Is(err, auth.ErrNoAccount):
		return fmt.Errorf("no panel account is called %q", username)
	case errors.As(err, &verr):
		return errors.New(verr.Message)
	}
	return err
}

// recordCLI writes an audit entry for an account change made with kage.
// The actor is root on the server; the target names the panel account.
func recordCLI(ctx context.Context, log *audit.Log, action, username string, err error) {
	result, detail := audit.ResultOf(err)
	log.Record(ctx, audit.Entry{
		Actor: "root", Module: "auth", Action: action, Target: "account " + username,
		Result: result, Detail: detail, Via: audit.ViaCLI,
	})
}

func (c *cli) listAccounts(ctx context.Context, args []string) error {
	if len(args) != 0 {
		return errUsage
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	svc, _, done, err := c.openAuth(ctx)
	if err != nil {
		return err
	}
	defer done()
	list, err := svc.Accounts(ctx)
	if err != nil {
		return err
	}
	c.printf("%-20s %-9s %-16s %-9s %s\n", "ACCOUNT", "ROLE", "LINUX USER", "STATE", "LAST SEEN")
	for _, a := range list {
		state, seen := "active", "never"
		if a.Disabled {
			state = "disabled"
		}
		if !a.LastSeen.IsZero() {
			seen = a.LastSeen.Local().Format("2006-01-02 15:04")
		}
		c.printf("%-20s %-9s %-16s %-9s %s\n", a.Username, a.Role, a.LinuxUser, state, seen)
	}
	return nil
}

func (c *cli) setLinuxUser(ctx context.Context, args []string) error {
	if len(args) != 2 {
		return errUsage
	}
	return c.changeAccount(ctx, args[0], "set linux user "+args[1], auth.AccountChange{LinuxUser: &args[1]},
		fmt.Sprintf("%s now runs terminals and file operations as %s. Its sessions were ended.", args[0], args[1]))
}

func (c *cli) setRole(ctx context.Context, args []string) error {
	if len(args) != 2 {
		return errUsage
	}
	return c.changeAccount(ctx, args[0], "set role "+args[1], auth.AccountChange{Role: &args[1]},
		fmt.Sprintf("%s is now %s. Its sessions were ended.", args[0], args[1]))
}

func (c *cli) changeAccount(ctx context.Context, username, action string, change auth.AccountChange, done string) error {
	if err := requireRoot(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	svc, _, log, closeDB, err := c.openDB(ctx)
	if err != nil {
		return err
	}
	defer closeDB()
	id, err := svc.AccountID(ctx, username)
	if err == nil {
		err = svc.UpdateAccount(ctx, id, change)
	}
	recordCLI(ctx, log, action, username, err)
	if errors.Is(err, auth.ErrLastAdmin) {
		return errors.New("this is the only admin; make another account an admin first")
	}
	if err != nil {
		return accountError(err, username)
	}
	c.println(done)
	return nil
}
