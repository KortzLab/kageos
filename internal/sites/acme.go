package sites

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-acme/lego/v5/acme"
	"github.com/go-acme/lego/v5/certcrypto"
	"github.com/go-acme/lego/v5/certificate"
	"github.com/go-acme/lego/v5/lego"
	"github.com/go-acme/lego/v5/providers/http/webroot"
	"github.com/go-acme/lego/v5/registration"
)

// LetsEncrypt is Let's Encrypt's production directory.
const LetsEncrypt = "https://acme-v02.api.letsencrypt.org/directory"

// RenewBefore is how long before expiry a certificate is renewed.
const RenewBefore = 30 * 24 * time.Hour

// ACME configures where certificates come from.
type ACME struct {
	// DirectoryURL is the ACME directory; Let's Encrypt unless set.
	DirectoryURL string
	// Email gets expiry notices from the certificate authority; optional.
	Email string
	// AccountDir keeps the ACME account key and registration.
	AccountDir string
}

type account struct {
	email string
	key   crypto.Signer
	reg   *acme.ExtendedAccount
}

func (a *account) GetEmail() string                       { return a.email }
func (a *account) GetRegistration() *acme.ExtendedAccount { return a.reg }
func (a *account) GetPrivateKey() crypto.Signer           { return a.key }

// loadAccount reads the ACME account, making a key on first use.
func (c ACME) loadAccount() (*account, error) {
	if err := os.MkdirAll(c.AccountDir, 0o700); err != nil {
		return nil, err
	}
	keyPath := filepath.Join(c.AccountDir, "account.key")
	a := &account{email: c.Email}
	data, err := os.ReadFile(keyPath) //nolint:gosec // KageOS's own account file
	switch {
	case errors.Is(err, os.ErrNotExist):
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, err
		}
		der, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600); err != nil {
			return nil, err
		}
		a.key = key
	case err != nil:
		return nil, err
	default:
		block, _ := pem.Decode(data)
		if block == nil {
			return nil, errors.New("the ACME account key is damaged")
		}
		key, err := x509.ParseECPrivateKey(block.Bytes)
		if err != nil {
			return nil, err
		}
		a.key = key
	}
	if reg, err := os.ReadFile(filepath.Join(c.AccountDir, "account.json")); err == nil {
		var r acme.ExtendedAccount
		if json.Unmarshal(reg, &r) == nil && r.Location != "" {
			a.reg = &r
		}
	}
	return a, nil
}

func (c ACME) saveRegistration(reg *acme.ExtendedAccount) error {
	data, err := json.Marshal(reg)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(c.AccountDir, "account.json"), data, 0o600)
}

// Issue gets a certificate for a site's domain through the HTTP-01
// challenge, which nginx answers from the webroot, then serves the site
// over HTTPS. Requesting a certificate agrees to the certificate
// authority's terms, which the desktop states before asking. Progress goes
// to out.
func (m *Manager) Issue(ctx context.Context, domain string, c ACME, out io.Writer) error {
	site, err := m.Get(ctx, domain)
	if err != nil {
		return err
	}
	err = m.issue(ctx, site, c, out)
	message := ""
	if err != nil {
		message = err.Error()
	}
	if _, dbErr := m.DB.ExecContext(ctx, "UPDATE sites SET tls_error = ? WHERE domain = ?", message, domain); dbErr != nil && err == nil {
		err = dbErr
	}
	return err
}

func (m *Manager) issue(ctx context.Context, site Site, c ACME, out io.Writer) error {
	if c.DirectoryURL == "" {
		c.DirectoryURL = LetsEncrypt
	}
	acct, err := c.loadAccount()
	if err != nil {
		return err
	}
	cfg := lego.NewConfig(acct)
	cfg.CADirURL = c.DirectoryURL
	client, err := lego.NewClient(cfg)
	if err != nil {
		return fmt.Errorf("reach the certificate authority: %w", err)
	}
	provider, err := webroot.NewHTTPProvider(m.Paths.Webroot)
	if err != nil {
		return err
	}
	if err := client.Challenge.SetHTTP01Provider(provider); err != nil {
		return err
	}
	if acct.reg == nil {
		_, _ = fmt.Fprintln(out, "Creating an account with the certificate authority")
		reg, err := client.Registration.Register(ctx, registration.RegisterOptions{TermsOfServiceAgreed: true})
		if err != nil {
			return fmt.Errorf("create the ACME account: %w", err)
		}
		acct.reg = reg
		if err := c.saveRegistration(reg); err != nil {
			return err
		}
	}
	_, _ = fmt.Fprintf(out, "Requesting a certificate for %s; the certificate authority checks the domain over port 80\n", site.Domain)
	res, err := client.Certificate.Obtain(ctx, certificate.ObtainRequest{Domains: []string{site.Domain}, Bundle: true, KeyType: certcrypto.EC256})
	if err != nil {
		return explainACME(err)
	}
	certPath, keyPath := m.certFiles(site.Domain)
	if err := os.MkdirAll(filepath.Dir(certPath), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(keyPath, res.PrivateKey, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(certPath, res.Certificate, 0o600); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(out, "Certificate issued; switching the site to HTTPS")
	site.TLS = true
	if err := m.apply(ctx, site); err != nil {
		return err
	}
	_, err = m.DB.ExecContext(ctx, "UPDATE sites SET tls = 1 WHERE domain = ?", site.Domain)
	return err
}

// explainACME turns the usual failures into advice.
func explainACME(err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "connection refused"), strings.Contains(msg, "Timeout during connect"), strings.Contains(msg, "timeout"):
		return fmt.Errorf("the certificate authority could not reach this server on port 80; check that the domain points here and that port 80 is open: %w", err)
	case strings.Contains(msg, "NXDOMAIN"), strings.Contains(msg, "no valid A records"), strings.Contains(msg, "DNS problem"):
		return fmt.Errorf("the domain does not point to this server yet; add an A or AAAA record and try again: %w", err)
	case strings.Contains(msg, "rateLimited"), strings.Contains(msg, "too many"):
		return fmt.Errorf("the certificate authority limits how often certificates are issued; try again later: %w", err)
	}
	return fmt.Errorf("the certificate was not issued: %w", err)
}

// Expiry returns when a site's certificate expires.
func (m *Manager) Expiry(domain string) (time.Time, error) {
	certPath, _ := m.certFiles(domain)
	data, err := os.ReadFile(certPath) //nolint:gosec // KageOS's own certificate file
	if err != nil {
		return time.Time{}, err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return time.Time{}, errors.New("the certificate file is damaged")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return time.Time{}, err
	}
	return cert.NotAfter, nil
}

// RenewDue renews the certificates that expire within RenewBefore and
// returns the domains renewed; failures are kept on the site for the
// desktop to show.
func (m *Manager) RenewDue(ctx context.Context, c ACME, out io.Writer) ([]string, error) {
	list, err := m.List(ctx)
	if err != nil {
		return nil, err
	}
	var renewed []string
	var errs []error
	for _, s := range list {
		if !s.TLS {
			continue
		}
		expiry, err := m.Expiry(s.Domain)
		if err == nil && m.Now().Add(RenewBefore).Before(expiry) {
			continue
		}
		if err := m.Issue(ctx, s.Domain, c, out); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", s.Domain, err))
			continue
		}
		renewed = append(renewed, s.Domain)
	}
	return renewed, errors.Join(errs...)
}

// Prepare makes the folders the sites need, and on systems whose nginx
// does not read conf.d (Arch), adds that include once, keeping a copy of
// the original nginx.conf.
func (m *Manager) Prepare() error {
	for _, dir := range []string{filepath.Join(m.Paths.Webroot, ".well-known", "acme-challenge"), m.Paths.NginxDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // nginx reads these
			return err
		}
	}
	if err := os.MkdirAll(m.Paths.Certs, 0o700); err != nil {
		return err
	}
	conf := filepath.Join(filepath.Dir(m.Paths.NginxDir), "nginx.conf")
	data, err := os.ReadFile(conf) //nolint:gosec // nginx's own configuration
	if err != nil || strings.Contains(string(data), "conf.d/") {
		return nil //nolint:nilerr // without nginx.conf there is nothing to add to
	}
	text := string(data)
	i := strings.Index(text, "http {")
	if i < 0 {
		return nil
	}
	if err := os.WriteFile(conf+".kageos-backup", data, 0o644); err != nil { //nolint:gosec // as nginx.conf
		return err
	}
	at := i + len("http {")
	text = text[:at] + "\n    include " + m.Paths.NginxDir + "/*.conf; # added by KageOS\n" + text[at:]
	return os.WriteFile(conf, []byte(text), 0o644) //nolint:gosec // as nginx.conf
}
