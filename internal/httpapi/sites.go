package httpapi

import (
	"context"
	"errors"
	"net/http"
	"os/exec"
	"time"

	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/jobs"
	"github.com/KortzLab/kageos/internal/sites"
)

const moduleSites = "sites"

func (a *api) registerSiteRoutes(mux *http.ServeMux) {
	read := func(h func(http.ResponseWriter, *http.Request, auth.Session)) http.HandlerFunc {
		return a.need(auth.ModSites, auth.Read, h)
	}
	write := func(h func(http.ResponseWriter, *http.Request, auth.Session)) http.HandlerFunc {
		return a.need(auth.ModSites, auth.Write, h)
	}
	mux.HandleFunc("GET /api/sites", read(a.listSites))
	mux.HandleFunc("POST /api/sites", write(a.saveSite(true)))
	mux.HandleFunc("POST /api/sites/install-nginx", write(a.installNginx))
	mux.HandleFunc("PUT /api/sites/{domain}", write(a.saveSite(false)))
	mux.HandleFunc("DELETE /api/sites/{domain}", write(a.deleteSite))
	mux.HandleFunc("POST /api/sites/{domain}/certificate", write(a.issueCertificate))
}

type siteItem struct {
	sites.Site
	// Expires is when the certificate expires; null without one.
	Expires *time.Time `json:"expires"`
}

func (a *api) listSites(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	list, err := a.Sites.List(r.Context())
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	items := make([]siteItem, 0, len(list))
	for _, s := range list {
		item := siteItem{Site: s}
		if s.TLS {
			if t, err := a.Sites.Expiry(s.Domain); err == nil {
				item.Expires = &t
			}
		}
		items = append(items, item)
	}
	_, err = exec.LookPath("nginx")
	writeJSON(w, http.StatusOK, map[string]any{"nginx": err == nil, "sites": items})
}

func (a *api) saveSite(create bool) func(http.ResponseWriter, *http.Request, auth.Session) {
	return func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var req sites.Site
		if decodeJSON(w, r, &req) != nil {
			return
		}
		if !create {
			req.Domain = r.PathValue("domain")
		}
		saved, err := a.Sites.Save(r.Context(), req, create)
		action := map[bool]string{true: "create site", false: "change site"}[create]
		a.record(r, sess, moduleSites, action, req.Domain+" ("+req.Kind+" "+req.Target+")", err)
		if a.writeSiteError(w, r, err) {
			return
		}
		writeJSON(w, http.StatusOK, saved)
	}
}

func (a *api) deleteSite(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	domain := r.PathValue("domain")
	if !a.requireConfirmed(w, r, sess, moduleSites, "delete site", domain) {
		return
	}
	err := a.Sites.Delete(r.Context(), domain)
	a.record(r, sess, moduleSites, "delete site", domain, err)
	if a.writeSiteError(w, r, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// issueCertificate requests a Let's Encrypt certificate as a job; the
// desktop states that this agrees to the certificate authority's terms.
func (a *api) issueCertificate(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	domain := r.PathValue("domain")
	if _, err := a.Sites.Get(r.Context(), domain); a.writeSiteError(w, r, err) {
		return
	}
	id := a.Jobs.Start(jobs.Spec{
		Module: moduleSites, Action: "certificate", Target: domain, Title: "Get a certificate for " + domain,
		Lock: "acme", AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r),
	}, func(ctx context.Context, out *jobs.Output) error {
		return a.Sites.Issue(ctx, domain, a.ACME, out)
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"job": id})
}

// installNginx installs nginx with the package manager and prepares it
// for KageOS's sites.
func (a *api) installNginx(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if !sess.Permissions.Can(auth.ModPackages, auth.Write) {
		writeForbidden(w)
		return
	}
	m, ok := a.packageManager(w)
	if !ok {
		return
	}
	id := a.Jobs.Start(jobs.Spec{
		Module: moduleSites, Action: "install nginx", Target: "nginx", Title: "Install nginx",
		Lock: modulePackages, AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r),
	}, func(ctx context.Context, out *jobs.Output) error {
		if err := m.Install(ctx, []string{"nginx"}, out); err != nil {
			return err
		}
		out.Line("Preparing nginx for KageOS's sites")
		if err := a.Sites.Prepare(); err != nil {
			return err
		}
		return a.Sites.Nginx.Reload(ctx)
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"job": id})
}

// writeSiteError answers for err, if there is one, and reports whether it did.
func (a *api) writeSiteError(w http.ResponseWriter, r *http.Request, err error) bool {
	var inv *sites.InvalidError
	switch {
	case err == nil:
		return false
	case errors.As(err, &inv):
		writeInvalid(w, inv.Field, inv.Message)
	case errors.Is(err, sites.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "No such site.")
	case errors.Is(err, sites.ErrExists):
		writeError(w, http.StatusConflict, "exists", "A site with this domain already exists.")
	default:
		a.writeServiceError(w, r, err)
	}
	return true
}
