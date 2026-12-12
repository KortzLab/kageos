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

	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/config"
	"github.com/KortzLab/kageos/internal/secrets"
	"github.com/KortzLab/kageos/internal/store"
)

// openAuth opens kaged's database directly. SQLite allows this while kaged
// runs; the changes take effect for kaged at once.
func (c *cli) openAuth(ctx context.Context) (*auth.Service, config.Config, func(), error) {
	if err := requireRoot(); err != nil {
		return nil, config.Config{}, nil, err
	}
	cfg, err := config.Load(c.configPath, os.Getenv)
	if err != nil {
		return nil, cfg, nil, err
	}
	db, err := store.Open(ctx, filepath.Join(cfg.DataDir, "kageos.db"))
	if err != nil {
		return nil, cfg, nil, err
	}
	if err := store.Migrate(ctx, db, store.Schema); err != nil {
		_ = db.Close()
		return nil, cfg, nil, err
	}
	box, err := secrets.Load(filepath.Join(cfg.DataDir, "secret.key"))
	if err != nil {
		_ = db.Close()
		return nil, cfg, nil, err
	}
	hostname, _ := os.Hostname()
	svc := auth.New(auth.Options{
		DB: db, Box: box, Hostname: hostname,
		Log:             slog.New(slog.NewTextHandler(io.Discard, nil)),
		IdleTimeout:     cfg.Session.IdleTimeout.Duration,
		AbsoluteTimeout: cfg.Session.AbsoluteTimeout.Duration,
	})
	return svc, cfg, func() { _ = db.Close() }, nil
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
		*host = primaryAddress()
	}
	base := "https://" + net.JoinHostPort(*host, port)
	if token == "" {
		c.printf("Setup is complete. Sign in at %s\n", base)
		return nil
	}
	c.printf("%s/setup#%s\n", base, token)
	return nil
}

// primaryAddress guesses the address people reach the server on: the
// first global unicast IPv4 address, else the host name.
func primaryAddress() string {
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if ipnet, ok := a.(*net.IPNet); ok && ipnet.IP.To4() != nil && ipnet.IP.IsGlobalUnicast() {
				return ipnet.IP.String()
			}
		}
	}
	host, _ := os.Hostname()
	return host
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
	svc, _, done, err := c.openAuth(ctx)
	if err != nil {
		return err
	}
	defer done()
	if err := svc.ResetPassword(ctx, args[0], password); err != nil {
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
	svc, _, done, err := c.openAuth(ctx)
	if err != nil {
		return err
	}
	defer done()
	r, err := svc.ResetSecondFactor(ctx, args[0])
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
