package main

import (
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdminThroughHTTP(t *testing.T) {
	request, register := newTestClient(t)
	admin := register("首位用户")
	member := register("普通用户")
	off := url.Values{"enabled": {"0"}}
	on := url.Values{"enabled": {"1"}}
	login := url.Values{"username": {"普通用户"}, "password": {"example password"}}

	for _, session := range []*http.Cookie{admin, member} {
		home := request("GET", "/", nil, session, http.StatusOK)
		if strings.Contains(home.Body.String(), `href="/admin"`) != (session == admin) {
			t.Fatal("admin link visibility does not match the account role")
		}
	}
	request("GET", "/admin", nil, nil, http.StatusSeeOther)
	request("GET", "/admin", nil, member, http.StatusForbidden)
	request("POST", "/admin/registration", off, member, http.StatusForbidden)
	request("POST", "/admin/users/2", off, member, http.StatusForbidden)
	request("POST", "/admin/users/1", off, admin, http.StatusForbidden)
	request("POST", "/admin/users/999", off, admin, http.StatusNotFound)
	request("POST", "/admin/registration", nil, admin, http.StatusBadRequest)
	page := request("GET", "/admin", nil, admin, http.StatusOK).Body.String()
	if !strings.Contains(page, "首位用户") || !strings.Contains(page, "普通用户") || strings.Contains(page, `action="/admin/users/1"`) {
		t.Fatal("unexpected user list or admin action")
	}

	request("POST", "/admin/registration", off, admin, http.StatusSeeOther)
	request("GET", "/register", nil, nil, http.StatusForbidden)
	request("POST", "/register", url.Values{"username": {"新用户"}, "password": {"example password"}}, nil, http.StatusForbidden)
	if strings.Contains(request("GET", "/login", nil, nil, http.StatusOK).Body.String(), "/register") {
		t.Fatal("login page still offers registration")
	}
	secondSession := request("POST", "/login", login, nil, http.StatusSeeOther).Result().Cookies()[0]
	request("POST", "/admin/registration", on, admin, http.StatusSeeOther)
	register("新用户")

	request("POST", "/notes", url.Values{"title": {"保留我的笔记"}}, member, http.StatusSeeOther)
	request("GET", "/notes/1", nil, admin, http.StatusNotFound)
	request("POST", "/admin/users/2", off, admin, http.StatusSeeOther)
	request("GET", "/", nil, member, http.StatusSeeOther)
	request("POST", "/markdown/preview", nil, secondSession, http.StatusUnauthorized)
	request("POST", "/login", login, nil, http.StatusForbidden)
	if !strings.Contains(request("GET", "/admin", nil, admin, http.StatusOK).Body.String(), "已禁用") {
		t.Fatal("disabled status was not displayed")
	}
	request("POST", "/admin/users/2", on, admin, http.StatusSeeOther)
	request("GET", "/", nil, member, http.StatusSeeOther)
	request("GET", "/", nil, secondSession, http.StatusSeeOther)
	fresh := request("POST", "/login", login, nil, http.StatusSeeOther).Result().Cookies()[0]
	if !strings.Contains(request("GET", "/", nil, fresh, http.StatusOK).Body.String(), "保留我的笔记") {
		t.Fatal("re-enabled account lost its notes")
	}
}

func TestConcurrentFirstRegistration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "concurrent.db")
	first, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	start := make(chan struct{})
	results := make(chan error, 2)
	for name, db := range map[string]*store{"alice": first, "bob": second} {
		go func() {
			<-start
			_, err := db.createUser(t.Context(), name, []byte{1}, []byte{2})
			results <- err
		}()
	}
	close(start)
	for range 2 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	users, err := first.users(t.Context())
	if err != nil || len(users) != 2 || !users[0].IsAdmin || users[1].IsAdmin {
		t.Fatalf("unexpected users after concurrent registration %v, err=%v", users, err)
	}
}

func TestAdminMigrationAndRestart(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "old.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacy.Exec(baseSchema + `
		INSERT INTO users VALUES (3, 'first', 'first', X'01', X'02'), (7, 'other', 'other', X'03', X'04');
		INSERT INTO notes(user_id, title, body, updated_at) VALUES (7, 'old note', 'text', 1);
	`)
	legacy.Close()
	if err != nil {
		t.Fatal(err)
	}
	db, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	users, err := db.users(ctx)
	if err != nil || len(users) != 2 || !users[0].IsAdmin || users[1].IsAdmin || !users[0].Enabled || !users[1].Enabled {
		t.Fatalf("unexpected migrated users %v, err=%v", users, err)
	}
	if err := db.setRegistrationOpen(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := db.setUserEnabled(ctx, 7, false); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	users, err = reopened.users(ctx)
	if err != nil || len(users) != 2 || !users[0].IsAdmin || users[1].Enabled {
		t.Fatalf("unexpected users after restart %v, err=%v", users, err)
	}
	if _, err := reopened.createUser(ctx, "late", []byte{1}, []byte{2}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected registration to remain closed, got %v", err)
	}
	if note, err := reopened.note(ctx, 7, 1); err != nil || note.Title != "old note" {
		t.Fatalf("unexpected migrated note %v, err=%v", note, err)
	}
}
