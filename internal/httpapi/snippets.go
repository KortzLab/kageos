package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/terminal"
)

type snippetResponse struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Command string `json:"command"`
}

func (a *api) listSnippets(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	list, err := a.Snippets.List(r.Context(), sess.AccountID)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	out := make([]snippetResponse, 0, len(list))
	for _, s := range list {
		out = append(out, snippetResponse(s))
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *api) addSnippet(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	var req struct {
		Name    string `json:"name"`
		Command string `json:"command"`
	}
	if decodeJSON(w, r, &req) != nil {
		return
	}
	s, err := a.Snippets.Add(r.Context(), sess.AccountID, req.Name, req.Command)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, snippetResponse(s))
}

func (a *api) deleteSnippet(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err == nil {
		err = a.Snippets.Delete(r.Context(), sess.AccountID, id)
	} else {
		err = terminal.ErrSnippetNotFound
	}
	switch {
	case errors.Is(err, terminal.ErrSnippetNotFound):
		writeError(w, http.StatusNotFound, "not_found", "No such snippet.")
	case err != nil:
		a.writeServiceError(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
