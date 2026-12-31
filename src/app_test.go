package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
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
	return newTestClientWithAccept(t, "")
}

func newTestClientWithAccept(t *testing.T, accept string) (testRequest, func(string) *http.Cookie) {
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
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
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

func TestNoteAutosave(t *testing.T) {
	request, register := newTestClientWithAccept(t, "application/json")
	owner := register("自动保存")
	other := register("另一账号")
	get := func(path string) string {
		return request(http.MethodGet, path, nil, owner, http.StatusOK).Body.String()
	}
	post := func(path string, session *http.Cookie, form url.Values, want int) *httptest.ResponseRecorder {
		return request(http.MethodPost, path, form, session, want)
	}
	page := get("/notes/new")
	field := func(name string) string {
		match := regexp.MustCompile("name=\"" + name + "\" value=\"([^\"]+)\"").FindStringSubmatch(page)
		if len(match) != 2 {
			t.Fatalf("new note is missing %q", name)
		}
		return match[1]
	}
	form := url.Values{"draft_key": {field("draft_key")}, "note_owner": {field("note_owner")},
		"title": {"  第一版  "}, "body": {"第一行\r\n第二行"}}
	post("/notes", nil, form, http.StatusUnauthorized)
	post("/notes", other, form, http.StatusForbidden)
	readSaved := func(path string) saveNoteResponse {
		t.Helper()
		resp := post(path, owner, form, http.StatusOK)
		if resp.Header().Get("Content-Type") != "application/json; charset=utf-8" || resp.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unexpected response headers %v", resp.Header())
		}
		var result saveNoteResponse
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	created := readSaved("/notes")
	if created.Path == "" || created.Title != "第一版" || created.Excerpt != "第一行 第二行" || created.FullDate == "" {
		t.Fatalf("unexpected first save response %+v", created)
	}
	form.Set("title", "重试后的标题")
	if retried := readSaved("/notes"); retried.Path != created.Path || retried.Title != "重试后的标题" {
		t.Fatalf("retry did not update the same note %+v", retried)
	}
	form.Del("draft_key")
	form.Set("body", "更新正文")
	post(created.Path, other, form, http.StatusNotFound)
	updated := readSaved(created.Path)
	if updated.Path != created.Path || updated.Excerpt != "更新正文" {
		t.Fatalf("unexpected update response %+v", updated)
	}
	form.Set("body", strings.Repeat("a", maxNoteBytes+1))
	if resp := post(created.Path, owner, form, http.StatusUnprocessableEntity); !strings.Contains(resp.Body.String(), "256 KB") {
		t.Fatal("oversized note did not return a validation message")
	}
	if edited := get(created.Path); !strings.Contains(edited, "\n更新正文</textarea>") {
		t.Fatal("the last confirmed body was not preserved")
	}
	if index := get("/"); strings.Count(index, "class=\"note-link\"") != 1 {
		t.Fatal("the first-save retry produced duplicate notes")
	}
}

const editorMarkdown = "## 实时预览\n\n**加粗** ~~删除线~~\n\n- [x] 已完成\n\n| 列一 | 列二 |\n| --- | --- |\n| 甲 | 乙 |\n\n\x60\x60\x60go\nfmt.Println(1)\n\x60\x60\x60\n\n<script>alert(1)</script>\n\n[危险链接](javascript:alert%281%29)"

func checkRenderedMarkdown(t *testing.T, html string) {
	t.Helper()
	for _, want := range []string{"<h2>实时预览</h2>", "<strong>加粗</strong>", "<del>删除线</del>", "type=\"checkbox\"", "<table>", "<code class=\"language-go\">"} {
		if !strings.Contains(html, want) {
			t.Errorf("preview is missing %q", want)
		}
	}
	for _, unsafe := range []string{"<script>alert(1)</script>", "href=\"javascript:"} {
		if strings.Contains(html, unsafe) {
			t.Errorf("preview contains unsafe HTML %q", unsafe)
		}
	}
}

func TestMarkdownEditorUsesOneEditingSurface(t *testing.T) {
	request, register := newTestClient(t)
	owner := register("编辑器测试")
	request(http.MethodPost, "/markdown/preview", nil, nil, http.StatusUnauthorized)
	newPage := request(http.MethodGet, "/notes/new", nil, owner, http.StatusOK).Body.String()
	for _, want := range []string{
		`data-markdown-action="bold"`, `data-markdown-action="task"`, `data-markdown-action="table"`,
		`id="table-size-grid"`, `data-table-size`, `data-insert-table`,
		`id="live-editor"`, `src="/static/editor.js"`,
	} {
		if !strings.Contains(newPage, want) {
			t.Errorf("editor is missing %q", want)
		}
	}
	if strings.Contains(newPage, "data-editor-modes") || strings.Contains(newPage, "id=\"markdown-preview\"") {
		t.Error("the editor should not have a separate preview surface")
	}

	saved := request(http.MethodPost, "/notes", url.Values{"title": {"Markdown 测试"}, "body": {editorMarkdown}}, owner, http.StatusSeeOther)
	page := request(http.MethodGet, saved.Header().Get("Location"), nil, owner, http.StatusOK).Body.String()
	if !strings.Contains(page, "## 实时预览\n\n**加粗**") {
		t.Error("saved Markdown source is missing from the editor")
	}
	if strings.Contains(page, "<script>alert(1)</script>") {
		t.Error("saved Markdown source should be escaped")
	}
}

func TestMarkdownPreviewResponse(t *testing.T) {
	app, err := newApp(nil, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, body string
		want       int
	}{
		{"markdown", editorMarkdown, http.StatusOK},
		{"limit", strings.Repeat("a", maxNoteBytes), http.StatusOK},
		{"too large", strings.Repeat("a", maxNoteBytes+1), http.StatusRequestEntityTooLarge},
		{"invalid UTF-8", "\xff", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			app.previewMarkdown(response, httptest.NewRequest(http.MethodPost, "/markdown/preview", strings.NewReader(tc.body)), user{})
			if response.Code != tc.want {
				t.Fatalf("preview returned %d, want %d", response.Code, tc.want)
			}
			if tc.name == "markdown" {
				checkRenderedMarkdown(t, response.Body.String())
			}
		})
	}
}
