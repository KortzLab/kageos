package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/KortzLab/kageos/internal/config"
	"github.com/KortzLab/kageos/internal/version"
)

// Where the installer puts things; uninstall removes exactly these.
const (
	unitPath   = "/etc/systemd/system/kaged.service"
	kagedPath  = "/usr/local/bin/kaged"
	kagePath   = "/usr/local/bin/kage"
	configDir  = "/etc/kageos"
	installURL = "https://github.com/KortzLab/kageos/releases/latest/download/install.sh"
)

func (c *cli) status(ctx context.Context) error {
	cfg, err := config.Load(c.configPath, os.Getenv)
	if err != nil {
		return err
	}
	state := "not installed"
	if out, err := exec.CommandContext(ctx, "systemctl", "is-active", "kaged").Output(); len(out) > 0 || err == nil {
		state = strings.TrimSpace(string(out))
	}
	c.printf("service:  %s\n", state)
	c.printf("version:  %s\n", version.Get())
	c.printf("listen:   %s\n", cfg.Listen)
	c.printf("data:     %s\n", cfg.DataDir)

	_, port, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return err
	}
	if health(ctx, port) {
		c.println("health:   ok")
		return nil
	}
	c.println("health:   not responding")
	return errors.New("kaged is not answering; see kage logs")
}

// health asks kaged over loopback whether it is up.
func health(ctx context.Context, port string) bool {
	client := &http.Client{Transport: &http.Transport{
		// Loopback to the same machine: the certificate is often the
		// self-signed one, and nothing crosses a network.
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // see above
	}}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://127.0.0.1:"+port+"/api/health", nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// logs replaces kage with journalctl following the kaged unit.
func (c *cli) logs(args []string) error {
	bin, err := exec.LookPath("journalctl")
	if err != nil {
		return errors.New("journalctl is not available on this system")
	}
	argv := append([]string{"journalctl", "--unit", "kaged", "--follow", "--lines", "100"}, args...)
	return syscall.Exec(bin, argv, os.Environ()) //nolint:gosec // fixed program; arguments are the caller's own journalctl options
}

// update downloads the latest release's installer and runs it in update
// mode. The installer verifies the release before replacing anything.
func (c *cli) update(ctx context.Context) error {
	if err := requireRoot(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, installURL, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("download the installer: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // read fully below
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download the installer: %s", resp.Status)
	}
	script, err := os.CreateTemp("", "kageos-install-*.sh")
	if err != nil {
		return err
	}
	defer os.Remove(script.Name()) //nolint:errcheck // a temporary file
	if _, err := io.Copy(script, io.LimitReader(resp.Body, 1<<20)); err != nil {
		_ = script.Close()
		return err
	}
	if err := script.Close(); err != nil {
		return err
	}
	cmd := exec.Command("sh", script.Name(), "--update") //nolint:gosec // our own downloaded installer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.in, c.out, c.err
	return cmd.Run()
}

// uninstall removes the service, the binaries, the configuration and the
// data. Sites, containers, packages and everything else configured through
// KageOS stay as they are.
func (c *cli) uninstall(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	fs.SetOutput(c.err)
	yes := fs.Bool("yes", false, "do not ask for confirmation")
	if fs.Parse(args) != nil || fs.NArg() != 0 {
		return errUsage
	}
	if err := requireRoot(); err != nil {
		return err
	}
	cfg, err := config.Load(c.configPath, os.Getenv)
	if err != nil {
		return err
	}
	rule, haveRule := readFirewallRecord()
	c.printf(`This removes KageOS:
  the kaged service and %s
  %s and %s
  the configuration in %s
  the data in %s, including all panel accounts
`, unitPath, kagedPath, kagePath, configDir, cfg.DataDir)
	if haveRule {
		c.printf("  the %s rule the installer added for %s\n", rule.tool, rule.port)
	}
	c.printf("Everything set up through KageOS (sites, containers, packages, users) stays.\n")
	if !*yes {
		c.printf(`Type "uninstall" to continue: `)
		answer, _ := bufio.NewReader(c.in).ReadString('\n')
		if strings.TrimSpace(answer) != "uninstall" {
			return errors.New("nothing was removed")
		}
	}

	steps := []struct {
		say string
		do  func() error
	}{
		{"Stopping and disabling kaged", func() error {
			return ignoreMissingUnit(exec.CommandContext(ctx, "systemctl", "disable", "--now", "kaged").Run())
		}},
		{"Removing " + unitPath, func() error { return removeIfExists(unitPath) }},
		{"Reloading systemd", func() error { return exec.CommandContext(ctx, "systemctl", "daemon-reload").Run() }},
		{"Removing " + configDir, func() error { return os.RemoveAll(configDir) }},
		{"Removing " + cfg.DataDir, func() error { return os.RemoveAll(filepath.Clean(cfg.DataDir)) }},
		{"Removing " + kagedPath, func() error { return removeIfExists(kagedPath) }},
		{"Removing " + kagePath, func() error { return removeIfExists(kagePath) }},
	}
	// The firewall rule goes before the configuration that records it. A
	// failure here is reported but does not stop the rest.
	if haveRule {
		c.printf("Closing %s in %s\n", rule.port, rule.tool)
		for _, args := range rule.closeCommands() {
			if out, err := exec.CommandContext(ctx, args[0], args[1:]...).CombinedOutput(); err != nil { //nolint:gosec // fixed programs; the port was validated
				c.eprintf("kage: could not close %s in %s: %v %s\n", rule.port, rule.tool, err, strings.TrimSpace(string(out)))
				break
			}
		}
	}
	for _, s := range steps {
		c.println(s.say)
		if err := s.do(); err != nil {
			return fmt.Errorf("%s: %w", strings.ToLower(s.say[:1])+s.say[1:], err)
		}
	}
	c.println("KageOS is removed.")
	return nil
}

func removeIfExists(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// ignoreMissingUnit treats "no such unit" as already stopped: uninstall may
// be run again after a partial removal.
func ignoreMissingUnit(err error) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return nil
	}
	return err
}

// firewallRecord is the rule the installer added to the server's firewall,
// as it wrote it to /etc/kageos/firewall: "ufw 7443/tcp".
type firewallRecord struct {
	tool string // ufw or firewalld
	port string // such as 7443/tcp
}

var portPattern = regexp.MustCompile(`^[0-9]{1,5}/tcp$`)

func readFirewallRecord() (firewallRecord, bool) {
	data, err := os.ReadFile(filepath.Join(configDir, "firewall"))
	if err != nil {
		return firewallRecord{}, false
	}
	return parseFirewallRecord(data)
}

func parseFirewallRecord(data []byte) (firewallRecord, bool) {
	fields := strings.Fields(string(data))
	if len(fields) != 2 || !portPattern.MatchString(fields[1]) || (fields[0] != "ufw" && fields[0] != "firewalld") {
		return firewallRecord{}, false
	}
	return firewallRecord{tool: fields[0], port: fields[1]}, true
}

func (r firewallRecord) closeCommands() [][]string {
	if r.tool == "ufw" {
		return [][]string{{"ufw", "delete", "allow", r.port}}
	}
	return [][]string{
		{"firewall-cmd", "--permanent", "--remove-port=" + r.port},
		{"firewall-cmd", "--reload"},
	}
}
