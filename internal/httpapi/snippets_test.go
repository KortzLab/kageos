package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"testing"
)

func TestSnippetEndpoints(t *testing.T) {
	srv := newTestServer(t)
	token, err := srv.auth.PrepareSetup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	browser := &session{t: t, h: srv.h, ip: "192.0.2.10"}
	runSetup(t, browser, token, srv.clock.now())

	rec := browser.send(http.MethodPost, "/api/terminal/snippets", map[string]string{"name": "Disk usage", "command": "df -h"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("add status = %d: %s", rec.Code, rec.Body)
	}
	added := decode[snippetResponse](t, rec)
	if added.Name != "Disk usage" || added.Command != "df -h" || added.ID == 0 {
		t.Errorf("added = %+v", added)
	}

	rec = browser.send(http.MethodPost, "/api/terminal/snippets", map[string]string{"name": "", "command": "ls"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("add without a name status = %d, want 422", rec.Code)
	}

	list := decode[[]snippetResponse](t, browser.send(http.MethodGet, "/api/terminal/snippets", nil))
	if len(list) != 1 || list[0] != added {
		t.Errorf("list = %+v", list)
	}

	path := "/api/terminal/snippets/" + strconv.FormatInt(added.ID, 10)
	if rec := browser.send(http.MethodDelete, path, nil); rec.Code != http.StatusNoContent {
		t.Errorf("delete status = %d", rec.Code)
	}
	for _, target := range []string{path, "/api/terminal/snippets/not-a-number"} {
		if rec := browser.send(http.MethodDelete, target, nil); rec.Code != http.StatusNotFound {
			t.Errorf("delete %s status = %d, want 404", target, rec.Code)
		}
	}

	anonymous := &session{t: t, h: srv.h, ip: "192.0.2.20"}
	if rec := anonymous.send(http.MethodGet, "/api/terminal/snippets", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("list without a session status = %d, want 401", rec.Code)
	}
}
