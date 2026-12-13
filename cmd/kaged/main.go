// Command kaged is the KageOS daemon.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/KortzLab/kageos/internal/assistant"
	"github.com/KortzLab/kageos/internal/audit"
	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/backups"
	"github.com/KortzLab/kageos/internal/catalogue"
	"github.com/KortzLab/kageos/internal/certs"
	"github.com/KortzLab/kageos/internal/compose"
	"github.com/KortzLab/kageos/internal/config"
	"github.com/KortzLab/kageos/internal/databases"
	"github.com/KortzLab/kageos/internal/deploys"
	"github.com/KortzLab/kageos/internal/docker"
	"github.com/KortzLab/kageos/internal/files"
	"github.com/KortzLab/kageos/internal/httpapi"
	"github.com/KortzLab/kageos/internal/jobs"
	"github.com/KortzLab/kageos/internal/packages"
	"github.com/KortzLab/kageos/internal/procs"
	"github.com/KortzLab/kageos/internal/secrets"
	"github.com/KortzLab/kageos/internal/services"
	"github.com/KortzLab/kageos/internal/sites"
	"github.com/KortzLab/kageos/internal/store"
	"github.com/KortzLab/kageos/internal/stream"
	"github.com/KortzLab/kageos/internal/sysinfo"
	"github.com/KortzLab/kageos/internal/sysusers"
	"github.com/KortzLab/kageos/internal/terminal"
	"github.com/KortzLab/kageos/internal/version"
	"github.com/KortzLab/kageos/web"
)

const shutdownTimeout = 10 * time.Second

func main() {
	// kaged runs itself, as a mapped user, to carry out file operations.
	if len(os.Args) > 1 && os.Args[1] == files.HelperCommand {
		os.Exit(files.Helper(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	configPath := flag.String("config", config.DefaultPath, "path to the configuration file")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("kaged", version.Get())
		return
	}
	if err := run(*configPath); err != nil {
		fmt.Fprintln(os.Stderr, "kaged:", err)
		os.Exit(1)
	}
}

func run(configPath string) error {
	cfg, err := config.Load(configPath, os.Getenv)
	if err != nil {
		return err
	}
	log := newLogger(cfg.Log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return fmt.Errorf("create data directory: %w", err)
	}
	db, err := store.Open(ctx, filepath.Join(cfg.DataDir, "kageos.db"))
	if err != nil {
		return err
	}
	defer func() {
		if err := db.Close(); err != nil {
			log.Error("close database", "err", err)
		}
	}()
	if err := store.Migrate(ctx, db, store.Schema); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}
	box, err := secrets.Load(filepath.Join(cfg.DataDir, "secret.key"))
	if err != nil {
		return err
	}
	hostname, err := os.Hostname()
	if err != nil {
		return err
	}
	authSvc := auth.New(auth.Options{
		DB:              db,
		Box:             box,
		Log:             log,
		IdleTimeout:     cfg.Session.IdleTimeout.Duration,
		AbsoluteTimeout: cfg.Session.AbsoluteTimeout.Duration,
		Hostname:        hostname,
		LinuxUsers:      sysusers.Mappable,
	})

	auditLog := audit.New(db, log, nil)
	jobManager := jobs.NewManager(func(info jobs.Info) {
		spec := info.Spec()
		result, detail := audit.OK, ""
		if info.State != jobs.Succeeded {
			result, detail = audit.Failed, info.Error
		}
		auditLog.Record(context.Background(), audit.Entry{
			AccountID: spec.AccountID, Actor: spec.Actor, IP: spec.IP, Module: spec.Module,
			Action: spec.Action, Target: spec.Target, Result: result, Detail: detail,
		})
	})

	// Without a supported package manager, the modules that install
	// software say so; the rest of KageOS works.
	packageManager, err := packages.Detect()
	if err != nil {
		log.Warn("installing software is unavailable", "err", err)
		packageManager = nil
	}
	databaseManager := &databases.Manager{Packages: packageManager, DumpDir: databases.DefaultDumpDir}
	backupManager := &backups.Manager{
		Store:    &backups.Store{DB: db, Box: box, Now: time.Now},
		Paths:    backups.DefaultPaths,
		Packages: packageManager,
		Dump:     databaseManager.DumpAll,
	}

	siteManager := &sites.Manager{
		DB: db, Now: time.Now, Nginx: sites.SystemNginx{},
		// Outside the data directory: nginx, which runs unprivileged, reads
		// the webroot, and sites keep their certificates if KageOS is
		// uninstalled.
		Paths: sites.DefaultPaths,
	}
	acmeConfig := sites.ACME{DirectoryURL: cfg.ACME.DirectoryURL, Email: cfg.ACME.Email, AccountDir: filepath.Join(cfg.DataDir, "acme")}
	if _, err := exec.LookPath("nginx"); err == nil {
		if err := siteManager.Prepare(); err != nil {
			log.Warn("preparing nginx for sites failed", "err", err)
		}
	}

	fileClient, err := files.NewClient()
	if err != nil {
		return err
	}
	uploads := files.NewUploads()
	go every(ctx, time.Hour, func() { httpapi.PruneUploads(ctx, uploads, fileClient, log) })

	terminals := terminal.NewManager(cfg.Terminal.IdleTimeout.Duration, log)
	terminalsDone := make(chan struct{})
	go func() {
		terminals.Run(ctx)
		close(terminalsDone)
	}()

	cert, err := loadCertificate(cfg)
	if err != nil {
		return err
	}
	static, err := web.Files()
	if err != nil {
		return err
	}

	srv := &http.Server{
		Handler: httpapi.New(httpapi.Options{
			DB:            db,
			Auth:          authSvc,
			Audit:         auditLog,
			Jobs:          jobManager,
			Packages:      packageManager,
			Services:      services.NewSystemd(),
			Docker:        docker.New(),
			InstallDocker: docker.Install,
			Compose:       &compose.Store{Dir: filepath.Join(cfg.DataDir, "compose")},
			Catalogue:     &catalogue.Catalogue{URL: cfg.Catalogue.URL},
			Sites:         siteManager,
			ACME:          acmeConfig,
			Databases:     databaseManager,
			Backups:       backupManager,
			Assistant:     &assistant.Manager{Store: &assistant.Store{DB: db, Box: box}, Now: time.Now, System: assistantSystem(hostname)},
			Metrics:       assistantMetrics(),
			Deploys:       &deploys.Manager{DB: db, Box: box, Paths: deploys.DefaultPaths, Now: time.Now, LinuxUsers: sysusers.Mappable, Systemctl: deploys.SystemSystemctl},
			Terminal:      terminals,
			Snippets:      &terminal.Snippets{DB: db, Now: time.Now},
			Stream:        newStreamHub(log, jobManager),
			Files:         fileClient,
			Uploads:       uploads,
			MaxUpload:     cfg.Files.MaxUploadBytes,
			Static:        static,
			Log:           log,
		}),
		TLSConfig: &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{cert},
		},
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.ServeTLS(ln, "", "") }()
	log.Info("kaged started", "addr", ln.Addr().String(), "version", version.Get().Version)

	if err := announceSetup(ctx, authSvc, log, hostname, ln.Addr()); err != nil {
		return err
	}
	go every(ctx, time.Hour, func() { pruneSessions(ctx, authSvc, log) })
	go every(ctx, 12*time.Hour, func() { renewCertificates(ctx, siteManager, acmeConfig, auditLog, log) })
	go every(ctx, time.Minute, func() { runDueBackups(ctx, jobManager, backupManager, log) })

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	// Shutdown leaves WebSockets alone; they close as their shells exit.
	<-terminalsDone
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// announceSetup prints the one-time setup link while no account exists. The
// token sits in the URL fragment, which browsers never send to the server,
// so it cannot end up in request logs or Referer headers.
func announceSetup(ctx context.Context, svc *auth.Service, log *slog.Logger, hostname string, addr net.Addr) error {
	token, err := svc.PrepareSetup(ctx)
	if err != nil || token == "" {
		return err
	}
	_, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return err
	}
	url := "https://" + net.JoinHostPort(hostname, port) + "/setup#" + token
	log.Warn("setup required: open the link to create the first account; it works once and expires in 24 hours", "url", url)
	return nil
}

// every runs fn each interval until ctx is cancelled.
func every(ctx context.Context, interval time.Duration, fn func()) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			fn()
		}
	}
}

func pruneSessions(ctx context.Context, svc *auth.Service, log *slog.Logger) {
	if n, err := svc.PruneSessions(ctx); err != nil {
		log.Error("prune sessions", "err", err)
	} else if n > 0 {
		log.Debug("pruned expired sessions", "count", n)
	}
}

// newStreamHub registers the live data browsers can subscribe to.
func newStreamHub(log *slog.Logger, jobManager *jobs.Manager) *stream.Hub {
	hub := stream.NewHub(log)
	hub.Register("jobs", time.Second, func() stream.Producer {
		return func(context.Context) (any, error) { return jobManager.List(), nil }
	})
	hub.Register("metrics", time.Second, func() stream.Producer {
		var c sysinfo.Collector
		return func(ctx context.Context) (any, error) { return c.Collect(ctx) }
	})
	hub.Register("processes", 2*time.Second, func() stream.Producer {
		l := procs.NewLister()
		return func(context.Context) (any, error) { return l.List() }
	})
	return hub
}

func newLogger(cfg config.Log) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.Level}
	if cfg.Format == "text" {
		return slog.New(slog.NewTextHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewJSONHandler(os.Stderr, opts))
}

// loadCertificate returns the configured certificate, or the self-signed one
// kept in the data directory. The self-signed certificate is checked for
// renewal at startup only; it is valid for 397 days.
func loadCertificate(cfg config.Config) (tls.Certificate, error) {
	if cfg.TLS.CertFile != "" {
		cert, err := tls.LoadX509KeyPair(cfg.TLS.CertFile, cfg.TLS.KeyFile)
		if err != nil {
			return tls.Certificate{}, fmt.Errorf("load tls certificate: %w", err)
		}
		return cert, nil
	}
	return certs.SelfSigned(filepath.Join(cfg.DataDir, "tls"), time.Now())
}

// assistantSystem is what the assistant's model is told first.
func assistantSystem(hostname string) string {
	return "You are the assistant of KageOS, the web panel of the Linux server " + hostname + ". " +
		"You help its administrators understand and run it. Look things up with the tools instead of guessing, " +
		"and say what you found. Tools that change the server run only once the person approves them, so propose " +
		"one only when it is the right next step, and say why. Only the tools this person may use are available. " +
		"Answer briefly and plainly, give units with numbers, and use sentence case."
}

// assistantMetrics reads metrics for the assistant: two samples a second
// apart, so CPU use is measured rather than zero.
func assistantMetrics() httpapi.Metrics {
	return func(ctx context.Context) (sysinfo.Metrics, error) {
		var c sysinfo.Collector
		if _, err := c.Collect(ctx); err != nil {
			return sysinfo.Metrics{}, err
		}
		select {
		case <-ctx.Done():
			return sysinfo.Metrics{}, ctx.Err()
		case <-time.After(time.Second):
		}
		return c.Collect(ctx)
	}
}

// runDueBackups starts the backup plans whose time has come, marking each
// as started first so it is not started again while it runs.
func runDueBackups(ctx context.Context, jobManager *jobs.Manager, m *backups.Manager, log *slog.Logger) {
	due, err := m.Store.Due(ctx)
	if err != nil {
		log.Warn("checking backup schedules failed", "err", err)
		return
	}
	for _, name := range due {
		if err := m.Store.Claim(ctx, name); err != nil {
			log.Warn("starting a backup failed", "plan", name, "err", err)
			continue
		}
		httpapi.StartBackup(jobManager, m, name, jobs.Spec{Actor: "schedule"})
	}
}

// renewCertificates renews site certificates that expire within a month,
// recording each renewal and failure in the audit log.
func renewCertificates(ctx context.Context, m *sites.Manager, c sites.ACME, auditLog *audit.Log, log *slog.Logger) {
	renewed, err := m.RenewDue(ctx, c, io.Discard)
	for _, domain := range renewed {
		auditLog.Record(ctx, audit.Entry{Actor: "kaged", Module: "sites", Action: "renew certificate", Target: domain})
	}
	if err != nil {
		log.Warn("certificate renewal failed", "err", err)
		auditLog.Record(ctx, audit.Entry{Actor: "kaged", Module: "sites", Action: "renew certificate", Result: audit.Failed, Detail: err.Error()})
	}
}
