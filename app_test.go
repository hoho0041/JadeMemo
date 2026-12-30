package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func TestPagesOmitInstallButton(t *testing.T) {
	app, err := newApp(nil, false)
	if err != nil {
		t.Fatal(err)
	}

	for _, page := range []struct {
		name     string
		template string
		data     pageData
	}{
		{name: "login", template: "auth"},
		{name: "register", template: "auth", data: pageData{Register: true}},
		{name: "workspace", template: "workspace"},
		{name: "admin", template: "admin"},
	} {
		t.Run(page.name, func(t *testing.T) {
			resp := httptest.NewRecorder()
			app.render(resp, http.StatusOK, page.template, page.data)
			if resp.Code != http.StatusOK {
				t.Fatalf("render returned %d, want %d", resp.Code, http.StatusOK)
			}
			if strings.Contains(resp.Body.String(), "安装应用") {
				t.Fatal("the page contains an install button")
			}
		})
	}
}

type testRequest func(method, path string, form url.Values, session *http.Cookie, want int) *httptest.ResponseRecorder

func newTestClient(t *testing.T) (testRequest, func(string) *http.Cookie) {
	t.Helper()
	db, err := openStore(filepath.Join(t.TempDir(), "青笺 #test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	app, err := newApp(db, false)
	if err != nil {
		t.Fatal(err)
	}
	handler := app.routes()

	request := func(method, path string, form url.Values, session *http.Cookie, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if session != nil {
			req.AddCookie(session)
		}
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		if resp.Code != want {
			t.Fatalf("%s %s returned %d, want %d\n%s", method, path, resp.Code, want, resp.Body.String())
		}
		return resp
	}

	register := func(username string) *http.Cookie {
		t.Helper()
		resp := request(http.MethodPost, "/register", url.Values{
			"username": {username}, "password": {"example password"},
		}, nil, http.StatusSeeOther)
		cookies := resp.Result().Cookies()
		if len(cookies) != 1 || !cookies[0].HttpOnly {
			t.Fatal("registration did not set an HttpOnly session cookie")
		}
		return cookies[0]
	}

	return request, register
}

func TestPrivateNotesThroughHTTP(t *testing.T) {
	request, register := newTestClient(t)
	signIn := request(http.MethodGet, "/", nil, nil, http.StatusSeeOther)
	if signIn.Header().Get("Location") != "/login" {
		t.Fatal("anonymous visitor was not sent to login")
	}
	request(http.MethodGet, "/login", nil, nil, http.StatusOK)
	owner := register("账号甲")
	other := register("账号乙")
	document := url.Values{"title": {"私有笔记"}, "body": {"\n# Markdown\r\n原始正文"}}
	saved := request(http.MethodPost, "/notes", document, owner, http.StatusSeeOther)
	privatePath := strings.SplitN(saved.Header().Get("Location"), "?", 2)[0]
	home := request(http.MethodGet, "/", nil, other, http.StatusOK)
	if strings.Contains(home.Body.String(), "私有笔记") {
		t.Fatal("another account's notes appeared in the list")
	}
	request(http.MethodGet, privatePath, nil, other, http.StatusNotFound)
	request(http.MethodPost, privatePath, url.Values{"title": {"不同的标题"}}, other, http.StatusNotFound)
	request(http.MethodPost, privatePath+"/delete", nil, other, http.StatusNotFound)
	view := request(http.MethodGet, privatePath, nil, owner, http.StatusOK)
	if !strings.Contains(view.Body.String(), "私有笔记") || !strings.Contains(view.Body.String(), "# Markdown\n原始正文") {
		t.Fatal("the owner's note changed")
	}
	if view.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("the private note response allowed caching")
	}
	request(http.MethodPost, privatePath, url.Values{"title": {"更新标题"}}, owner, http.StatusSeeOther)
	updated := request(http.MethodGet, privatePath, nil, owner, http.StatusOK)
	if !strings.Contains(updated.Body.String(), "更新标题") {
		t.Fatal("the owner could not update the note")
	}
	request(http.MethodPost, privatePath+"/delete", nil, owner, http.StatusSeeOther)
	request(http.MethodGet, privatePath, nil, owner, http.StatusNotFound)
	request(http.MethodPost, "/logout", nil, owner, http.StatusSeeOther)
	request(http.MethodGet, "/", nil, owner, http.StatusSeeOther)
}
