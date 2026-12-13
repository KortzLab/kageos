package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"time"

	"github.com/KortzLab/kageos/internal/assistant"
	"github.com/KortzLab/kageos/internal/audit"
	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/backups"
	"github.com/KortzLab/kageos/internal/databases"
	"github.com/KortzLab/kageos/internal/deploys"
	"github.com/KortzLab/kageos/internal/docker"
	"github.com/KortzLab/kageos/internal/jobs"
	"github.com/KortzLab/kageos/internal/services"
	"github.com/KortzLab/kageos/internal/sysinfo"
)

const moduleAssistant = "assistant"

func (a *api) registerAssistantRoutes(mux *http.ServeMux) {
	if a.Assistant == nil {
		return
	}
	use := func(h func(http.ResponseWriter, *http.Request, auth.Session)) http.HandlerFunc {
		return a.need(auth.ModAssistant, auth.Write, h)
	}
	admin := func(h func(http.ResponseWriter, *http.Request, auth.Session)) http.HandlerFunc {
		return a.need(auth.ModAccounts, auth.Write, h)
	}
	mux.HandleFunc("GET /api/assistant/settings", use(a.assistantSettings))
	mux.HandleFunc("PUT /api/assistant/settings", admin(a.saveAssistantSettings))
	mux.HandleFunc("DELETE /api/assistant/settings", admin(a.deleteAssistantSettings))
	mux.HandleFunc("POST /api/assistant/models", admin(a.assistantModels))
	mux.HandleFunc("POST /api/assistant/conversations", use(a.startConversation))
	mux.HandleFunc("POST /api/assistant/conversations/{id}/messages", use(a.sendMessage))
	mux.HandleFunc("POST /api/assistant/conversations/{id}/calls/{call}", use(a.resolveCall))
	mux.HandleFunc("DELETE /api/assistant/conversations/{id}", use(a.endConversation))
}

func (a *api) assistantSettings(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	st, err := a.Assistant.Store.Get(r.Context())
	if errors.Is(err, assistant.ErrNotConfigured) {
		writeJSON(w, http.StatusOK, map[string]any{"configured": false})
		return
	}
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"configured": true, "settings": st})
}

// saveAssistantSettings chooses the provider. It decides where messages
// and tool results are sent, so it needs a confirmation.
func (a *api) saveAssistantSettings(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	var st assistant.Settings
	if decodeJSON(w, r, &st) != nil {
		return
	}
	if !a.requireConfirmed(w, r, sess, moduleAssistant, "change provider", st.Provider) {
		return
	}
	err := a.Assistant.Store.Save(r.Context(), st)
	a.record(r, sess, moduleAssistant, "change provider", st.Provider+" "+st.Model, err)
	if a.writeAssistantError(w, r, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) deleteAssistantSettings(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	err := a.Assistant.Store.Delete(r.Context())
	a.record(r, sess, moduleAssistant, "turn off", "", err)
	if a.writeAssistantError(w, r, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// assistantModels lists the models a provider offers with the settings
// being entered.
func (a *api) assistantModels(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	var st assistant.Settings
	if decodeJSON(w, r, &st) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	models, err := a.Assistant.Store.List(ctx, st)
	if a.writeAssistantError(w, r, err) {
		return
	}
	if models == nil {
		models = []string{}
	}
	writeJSON(w, http.StatusOK, map[string][]string{"models": models})
}

func (a *api) startConversation(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if _, err := a.Assistant.Store.Get(r.Context()); a.writeAssistantError(w, r, err) {
		return
	}
	c := a.Assistant.Start(sess.AccountID)
	writeJSON(w, http.StatusOK, map[string]string{"id": c.ID})
}

func (a *api) endConversation(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	a.Assistant.End(sess.AccountID, r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) sendMessage(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	c, err := a.Assistant.Get(sess.AccountID, r.PathValue("id"))
	if a.writeAssistantError(w, r, err) {
		return
	}
	var req struct {
		Text string `json:"text"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	events, err := a.Assistant.Send(r.Context(), c, req.Text, a.assistantTools(r, sess))
	a.record(r, sess, moduleAssistant, "ask", truncate(req.Text, 200), err)
	if a.writeAssistantError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (a *api) resolveCall(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	c, err := a.Assistant.Get(sess.AccountID, r.PathValue("id"))
	if a.writeAssistantError(w, r, err) {
		return
	}
	var req struct {
		Approve bool `json:"approve"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	events, err := a.Assistant.Resolve(r.Context(), c, r.PathValue("call"), req.Approve, a.assistantTools(r, sess))
	if a.writeAssistantError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (a *api) writeAssistantError(w http.ResponseWriter, r *http.Request, err error) bool {
	var (
		inv    *assistant.InvalidError
		apiErr *assistant.APIError
	)
	switch {
	case err == nil:
		return false
	case errors.As(err, &inv):
		writeInvalid(w, inv.Field, inv.Message)
	case errors.Is(err, assistant.ErrNotConfigured):
		writeError(w, http.StatusConflict, "not_configured", "The assistant is not set up yet. An administrator chooses its provider in Settings.")
	case errors.Is(err, assistant.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "This conversation has ended. Start a new one.")
	case errors.Is(err, assistant.ErrNoCall), errors.Is(err, assistant.ErrBusy):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.As(err, &apiErr), strings.HasPrefix(err.Error(), "could not reach the provider"), strings.HasPrefix(err.Error(), "the provider"):
		writeError(w, http.StatusBadGateway, "provider", err.Error())
	default:
		a.writeServiceError(w, r, err)
	}
	return true
}

// object is a JSON schema of an object with string properties.
func object(required []string, props map[string]map[string]any) map[string]any {
	properties := map[string]any{}
	for k, v := range props {
		properties[k] = v
	}
	s := map[string]any{"type": "object", "properties": properties}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func text(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func choice(description string, values ...string) map[string]any {
	return map[string]any{"type": "string", "description": description, "enum": values}
}

func asJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

func lines(args map[string]any) int {
	n, _ := args["lines"].(float64)
	if n <= 0 || n > 200 {
		return 80
	}
	return int(n)
}

// assistantTools are the tools the account may use: each needs the level
// its module needs in the desktop. Actions are audited as the account's,
// noting the assistant.
func (a *api) assistantTools(r *http.Request, sess auth.Session) []assistant.Tool {
	p := sess.Permissions
	var tools []assistant.Tool
	parse := func(raw json.RawMessage) map[string]any {
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		if m == nil {
			m = map[string]any{}
		}
		return m
	}
	str := func(m map[string]any, k string) string {
		s, _ := m[k].(string)
		return s
	}
	audited := func(module, action, target string, err error) {
		res, detail := audit.OK, "approved in the assistant"
		if err != nil {
			res, detail = audit.Failed, err.Error()
		}
		a.Audit.Record(context.WithoutCancel(r.Context()), audit.Entry{
			AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r), Module: module, Action: action, Target: target, Result: res, Detail: detail,
		})
	}

	if p.Can(auth.ModProcesses, auth.Read) && a.Metrics != nil {
		tools = append(tools, assistant.Tool{
			Name:        "system_overview",
			Description: "CPU, memory, swap, load, uptime and disk usage of the server. Memory and disk sizes are in bytes.",
			Run: func(ctx context.Context, _ json.RawMessage) (string, error) {
				m, err := a.Metrics(ctx)
				if err != nil {
					return "", err
				}
				m.Network, m.Temperatures = nil, nil
				return asJSON(m)
			},
		})
	}
	if p.Can(auth.ModServices, auth.Read) && a.Services != nil {
		tools = append(tools, assistant.Tool{
			Name:        "list_services",
			Description: "Lists systemd services with their state. Use state=problems for failed or not running ones only.",
			Parameters:  object(nil, map[string]map[string]any{"state": choice("Which services to list.", "problems", "all")}),
			Run: func(ctx context.Context, raw json.RawMessage) (string, error) {
				units, err := a.Services.List(ctx)
				if err != nil {
					return "", err
				}
				all := str(parse(raw), "state") == "all"
				var b strings.Builder
				for _, u := range units {
					if all || u.ActiveState == "failed" || (u.ActiveState != "active" && u.SubState != "dead" && u.SubState != "exited") || u.ActiveState == "activating" {
						fmt.Fprintf(&b, "%s %s/%s %s\n", u.Name, u.ActiveState, u.SubState, u.Description)
					}
				}
				if b.Len() == 0 {
					return "No services with problems.", nil
				}
				return b.String(), nil
			},
		}, assistant.Tool{
			Name:        "service_logs",
			Description: "A service's state and the last lines of its journal.",
			Parameters:  object([]string{"unit"}, map[string]map[string]any{"unit": text("The unit, such as nginx.service."), "lines": {"type": "integer", "description": "How many lines, up to 200."}}),
			Run: func(ctx context.Context, raw json.RawMessage) (string, error) {
				args := parse(raw)
				unit, err := a.Services.Get(ctx, str(args, "unit"))
				if err != nil {
					return "", err
				}
				out, _ := exec.CommandContext(ctx, "journalctl", "--unit", unit.Name, "--lines", fmt.Sprint(lines(args)), "--no-pager", "--output", "short-iso").Output() //nolint:gosec // a unit systemd knows
				return fmt.Sprintf("%s: %s/%s, %s, PID %d\n\n%s", unit.Name, unit.ActiveState, unit.SubState, unit.FileState, unit.MainPID, out), nil
			},
		})
	}
	if p.Can(auth.ModServices, auth.Write) && a.Services != nil {
		tools = append(tools, assistant.Tool{
			Name:        "service_action",
			Description: "Starts, stops or restarts a systemd service. The person approves it first.",
			Parameters:  object([]string{"unit", "action"}, map[string]map[string]any{"unit": text("The unit, such as nginx.service."), "action": choice("What to do.", "start", "stop", "restart")}),
			Action:      true,
			Summary: func(raw json.RawMessage) string {
				args := parse(raw)
				return fmt.Sprintf("%s %s", sentence(str(args, "action")), str(args, "unit"))
			},
			Run: func(ctx context.Context, raw json.RawMessage) (string, error) {
				args := parse(raw)
				action := services.Action(str(args, "action"))
				if action != services.Start && action != services.Stop && action != services.Restart {
					return "", errors.New("use start, stop or restart")
				}
				err := a.Services.Do(ctx, str(args, "unit"), action)
				audited("services", string(action), str(args, "unit"), err)
				if err != nil {
					return "", err
				}
				u, _ := a.Services.Get(ctx, str(args, "unit"))
				return fmt.Sprintf("Done. %s is now %s/%s.", u.Name, u.ActiveState, u.SubState), nil
			},
		})
	}
	if p.Can(auth.ModDocker, auth.Read) && a.Docker != nil {
		tools = append(tools, assistant.Tool{
			Name:        "list_containers",
			Description: "Lists Docker containers with their image, state and Compose project.",
			Run: func(ctx context.Context, _ json.RawMessage) (string, error) {
				list, err := a.Docker.Containers(ctx)
				if err != nil {
					return "", err
				}
				var b strings.Builder
				for _, c := range list {
					fmt.Fprintf(&b, "%s image=%s state=%s (%s) project=%s\n", c.Name, c.Image, c.State, c.Status, c.Project)
				}
				if b.Len() == 0 {
					return "No containers.", nil
				}
				return b.String(), nil
			},
		}, assistant.Tool{
			Name:        "container_logs",
			Description: "The last lines a Docker container wrote.",
			Parameters:  object([]string{"name"}, map[string]map[string]any{"name": text("The container's name."), "lines": {"type": "integer", "description": "How many lines, up to 200."}}),
			Run: func(ctx context.Context, raw json.RawMessage) (string, error) {
				args := parse(raw)
				if !docker.ValidName(str(args, "name")) {
					return "", errors.New("not a container name")
				}
				var out bytes.Buffer
				err := a.Docker.Logs(ctx, str(args, "name"), lines(args), &out)
				return out.String(), err
			},
		})
	}
	if p.Can(auth.ModDocker, auth.Write) && a.Docker != nil {
		tools = append(tools, assistant.Tool{
			Name:        "container_action",
			Description: "Starts, stops or restarts a Docker container. The person approves it first.",
			Parameters:  object([]string{"name", "action"}, map[string]map[string]any{"name": text("The container's name."), "action": choice("What to do.", "start", "stop", "restart")}),
			Action:      true,
			Summary: func(raw json.RawMessage) string {
				args := parse(raw)
				return fmt.Sprintf("%s the container %s", sentence(str(args, "action")), str(args, "name"))
			},
			Run: func(ctx context.Context, raw json.RawMessage) (string, error) {
				args := parse(raw)
				action := docker.Action(str(args, "action"))
				if (action != docker.Start && action != docker.Stop && action != docker.Restart) || !docker.ValidName(str(args, "name")) {
					return "", errors.New("use start, stop or restart on a container name")
				}
				err := a.Docker.Do(ctx, str(args, "name"), action)
				audited("docker", string(action), str(args, "name"), err)
				if err != nil {
					return "", err
				}
				return "Done.", nil
			},
		})
	}
	if p.Can(auth.ModSites, auth.Read) {
		if a.Sites != nil {
			tools = append(tools, assistant.Tool{
				Name:        "list_sites",
				Description: "Lists the websites nginx serves: domain, kind, target and HTTPS state.",
				Run: func(ctx context.Context, _ json.RawMessage) (string, error) {
					list, err := a.Sites.List(ctx)
					if err != nil {
						return "", err
					}
					return asJSON(list)
				},
			})
		}
		if a.Deploys != nil {
			tools = append(tools, assistant.Tool{
				Name:        "list_apps",
				Description: "Lists the apps deployed from Git: repository, branch, port, service state, last deploy and its error.",
				Run: func(ctx context.Context, _ json.RawMessage) (string, error) {
					list, err := a.Deploys.List(ctx)
					if err != nil {
						return "", err
					}
					var b strings.Builder
					for _, app := range list {
						state, _ := exec.CommandContext(ctx, "systemctl", "show", "--property=ActiveState", "--value", deploys.Unit(app.Name)).Output() //nolint:gosec // validated name
						fmt.Fprintf(&b, "%s repo=%s branch=%s port=%d state=%s commit=%s last_error=%q\n",
							app.Name, app.Repo, app.Branch, app.Port, strings.TrimSpace(string(state)), app.LastCommit, app.LastError)
					}
					if b.Len() == 0 {
						return "No apps.", nil
					}
					return b.String(), nil
				},
			})
		}
	}
	if p.Can(auth.ModSites, auth.Write) && a.Deploys != nil {
		tools = append(tools, assistant.Tool{
			Name:        "deploy_app",
			Description: "Deploys an app's branch again: fetches, builds and restarts it. The person approves it first.",
			Parameters:  object([]string{"name"}, map[string]map[string]any{"name": text("The app's name.")}),
			Action:      true,
			Summary:     func(raw json.RawMessage) string { return "Deploy " + str(parse(raw), "name") },
			Run: func(ctx context.Context, raw json.RawMessage) (string, error) {
				name := str(parse(raw), "name")
				if _, err := a.Deploys.Get(ctx, name); err != nil {
					return "", err
				}
				id := a.startDeploy(name, jobs.Spec{AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r)})
				return "Started; it runs as job " + id + ", shown in the Jobs app.", nil
			},
		})
	}
	if p.Can(auth.ModBackups, auth.Read) && a.Backups != nil {
		tools = append(tools, assistant.Tool{
			Name:        "list_backup_plans",
			Description: "Lists backup plans: what, where to, schedule, last run and its error.",
			Run: func(ctx context.Context, _ json.RawMessage) (string, error) {
				list, err := a.Backups.Store.List(ctx)
				if err != nil {
					return "", err
				}
				type plan struct {
					backups.Plan
					Restic string `json:"restic_version"`
				}
				out := make([]plan, 0, len(list))
				for _, p := range list {
					out = append(out, plan{Plan: p, Restic: a.Backups.Available(ctx)})
				}
				return asJSON(out)
			},
		})
	}
	if p.Can(auth.ModBackups, auth.Write) && a.Backups != nil {
		tools = append(tools, assistant.Tool{
			Name:        "run_backup",
			Description: "Runs a backup plan now. The person approves it first.",
			Parameters:  object([]string{"plan"}, map[string]map[string]any{"plan": text("The plan's name.")}),
			Action:      true,
			Summary:     func(raw json.RawMessage) string { return "Back up " + str(parse(raw), "plan") + " now" },
			Run: func(ctx context.Context, raw json.RawMessage) (string, error) {
				name := str(parse(raw), "plan")
				if _, err := a.Backups.Store.Get(ctx, name); err != nil {
					return "", err
				}
				id := StartBackup(a.Jobs, a.Backups, name, jobs.Spec{AccountID: sess.AccountID, Actor: sess.Username, IP: clientIP(r)})
				return "Started; it runs as job " + id + ", shown in the Jobs app.", nil
			},
		})
	}
	if p.Can(auth.ModDatabases, auth.Read) && a.Databases != nil {
		tools = append(tools, assistant.Tool{
			Name:        "database_servers",
			Description: "Which database servers are installed and running, with versions, and the databases of MariaDB and PostgreSQL with sizes in bytes.",
			Run: func(ctx context.Context, _ json.RawMessage) (string, error) {
				type server struct {
					databases.Status
					Databases []databases.Database `json:"databases,omitempty"`
				}
				var out []server
				for _, kind := range databases.Kinds {
					s := server{Status: a.Databases.Status(ctx, kind)}
					if s.Running && (kind == databases.MariaDB || kind == databases.PostgreSQL) {
						s.Databases, _ = a.Databases.Databases(ctx, kind)
					}
					out = append(out, s)
				}
				return asJSON(out)
			},
		})
	}
	if p.Can(auth.ModAudit, auth.Read) {
		tools = append(tools, assistant.Tool{
			Name:        "recent_activity",
			Description: "The newest entries of the audit log: who did what, when, and whether it worked.",
			Parameters:  object(nil, map[string]map[string]any{"module": text("Only this module, such as services or docker."), "lines": {"type": "integer", "description": "How many entries, up to 200."}}),
			Run: func(ctx context.Context, raw json.RawMessage) (string, error) {
				args := parse(raw)
				list, err := a.Audit.List(ctx, audit.Query{Module: str(args, "module"), Limit: lines(args)})
				if err != nil {
					return "", err
				}
				var b strings.Builder
				for _, e := range list {
					fmt.Fprintf(&b, "%s %s %s %s %s %s %s\n", e.Time.Format(time.RFC3339), e.Actor, e.Module, e.Action, e.Target, e.Result, e.Detail)
				}
				return b.String(), nil
			},
		})
	}
	return tools
}

// sentence starts a word the model sent with a capital letter.
func sentence(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// Metrics reads the server's metrics for the assistant.
type Metrics func(ctx context.Context) (sysinfo.Metrics, error)
