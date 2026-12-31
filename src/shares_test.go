package main

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func TestNoteSharingThroughHTTP(t *testing.T) {
	request, register := newTestClient(t)
	other := register("旁观账号")
	owner := register("分享账号")
	get := func(path string, session *http.Cookie) string {
		t.Helper()
		return request(http.MethodGet, path, nil, session, http.StatusOK).Body.String()
	}
	create := func(title, body string, session *http.Cookie) string {
		t.Helper()
		response := request(http.MethodPost, "/notes", url.Values{"title": {title}, "body": {body}}, session, http.StatusSeeOther)
		return strings.SplitN(response.Header().Get("Location"), "?", 2)[0]
	}
	shareLink := regexp.MustCompile(`href="(/share/[A-Z2-7]+)"`)
	publish := func(path string, session *http.Cookie) string {
		t.Helper()
		response := request(http.MethodPost, path+"/share", nil, session, http.StatusSeeOther)
		page := get(response.Header().Get("Location"), session)
		match := shareLink.FindStringSubmatch(page)
		if len(match) != 2 || !strings.Contains(page, `class="share-badge">已分享`) {
			t.Fatal("shared note is missing its link or badge")
		}
		return match[1]
	}

	path := create("共享的资料", editorMarkdown, owner)
	create("未分享的资料", "仅本人可见", owner)
	otherPath := create("另一个账号的笔记", "另一个账号的正文", other)
	otherLink := publish(otherPath, other)

	request(http.MethodGet, "/shares", nil, nil, http.StatusSeeOther)
	request(http.MethodPost, path+"/share", nil, nil, http.StatusSeeOther)
	request(http.MethodPost, path+"/share", nil, other, http.StatusNotFound)
	request(http.MethodGet, path+"/share", nil, owner, http.StatusMethodNotAllowed)
	request(http.MethodGet, "/share/unknown", nil, nil, http.StatusNotFound)
	if summary := get("/shares", owner); !strings.Contains(summary, "暂无已分享的笔记") || shareLink.MatchString(summary) {
		t.Fatal("an account with no shares did not get an empty list")
	}

	publicLink := publish(path, owner)
	if repeated := publish(path, owner); repeated != publicLink {
		t.Fatal("publishing twice changed the link")
	}
	if list := get("/", owner); strings.Count(list, `class="share-badge">已分享`) != 1 || strings.Contains(list, publicLink) {
		t.Fatal("the note list did not show exactly one badge without the link")
	}
	public := request(http.MethodGet, publicLink, nil, nil, http.StatusOK)
	for header, want := range map[string]string{"Cache-Control": "no-store", "Referrer-Policy": "no-referrer", "X-Robots-Tag": "noindex, nofollow"} {
		if got := public.Header().Get(header); got != want {
			t.Errorf("public response %s = %q, want %q", header, got, want)
		}
	}
	publicBody := public.Body.String()
	checkRenderedMarkdown(t, publicBody)
	if !strings.Contains(publicBody, "共享的资料") || strings.Contains(publicBody, "note-form") || strings.Contains(publicBody, "未分享的资料") {
		t.Fatal("the public view did not show only the shared note")
	}
	request(http.MethodPost, publicLink, nil, nil, http.StatusMethodNotAllowed)
	request(http.MethodGet, path, nil, other, http.StatusNotFound)
	request(http.MethodPost, path, url.Values{"title": {"越权修改"}}, other, http.StatusNotFound)
	summary := get("/shares", owner)
	if !strings.Contains(summary, publicLink) || strings.Contains(summary, otherLink) || strings.Contains(summary, "未分享的资料") {
		t.Fatal("the owner share list was not restricted to active shares for that account")
	}
	for _, want := range []string{
		`class="workspace-page"`, `href="/shares" aria-current="page"`, `class="category-list"`,
		`href="` + path + `?from=shares"`, `data-copy-share`, `action="` + path + `/unshare?from=shares"`,
	} {
		if !strings.Contains(summary, want) {
			t.Errorf("shares workspace is missing %q", want)
		}
	}
	editor := get(path+"?from=shares", owner)
	if !strings.Contains(editor, `id="note-form"`) || !strings.Contains(editor, `href="`+path+`?from=shares" aria-current="page"`) ||
		!strings.Contains(editor, `class="mobile-back" href="/shares"`) {
		t.Fatal("opening a shared note did not preserve its list and mobile return link")
	}
	if summary := get("/shares", other); strings.Contains(summary, publicLink) || !strings.Contains(summary, otherLink) {
		t.Fatal("the other account saw the owner's link or did not see its own")
	}

	request(http.MethodPost, path, url.Values{"title": {"共享的资料新版"}, "body": {"**已更新**"}}, owner, http.StatusSeeOther)
	if updated := get(publicLink, nil); !strings.Contains(updated, "<strong>已更新</strong>") {
		t.Fatal("the share did not show the latest saved content")
	}
	request(http.MethodPost, "/admin/users/2", url.Values{"enabled": {"0"}}, other, http.StatusSeeOther)
	request(http.MethodGet, publicLink, nil, nil, http.StatusNotFound)
	request(http.MethodPost, "/admin/users/2", url.Values{"enabled": {"1"}}, other, http.StatusSeeOther)
	signIn := request(http.MethodPost, "/login", url.Values{"username": {"分享账号"}, "password": {"example password"}}, nil, http.StatusSeeOther)
	owner = signIn.Result().Cookies()[0]
	request(http.MethodGet, publicLink, nil, nil, http.StatusOK)

	revoke := url.Values{"share_token": {strings.TrimPrefix(publicLink, "/share/")}}
	request(http.MethodPost, path+"/unshare", revoke, nil, http.StatusSeeOther)
	request(http.MethodPost, path+"/unshare", revoke, other, http.StatusNotFound)
	request(http.MethodGet, publicLink, nil, nil, http.StatusOK)
	response := request(http.MethodPost, path+"/unshare?from=shares", revoke, owner, http.StatusSeeOther)
	if location := response.Header().Get("Location"); location != "/shares?unshared=1" || shareLink.MatchString(get(location, owner)) {
		t.Fatal("revoking from the list did not return to the updated share list")
	}
	request(http.MethodGet, publicLink, nil, nil, http.StatusNotFound)
	if list := get("/", owner); strings.Contains(list, `class="share-badge">已分享`) {
		t.Fatal("the badge remained after revocation")
	}
	if note := get(path, owner); !strings.Contains(note, "共享的资料新版") || shareLink.MatchString(note) {
		t.Fatal("revocation changed the private note or left its link visible")
	}

	newLink := publish(path, owner)
	if newLink == publicLink {
		t.Fatal("sharing again reactivated the old link")
	}
	request(http.MethodPost, path+"/unshare", revoke, owner, http.StatusSeeOther)
	request(http.MethodGet, publicLink, nil, nil, http.StatusNotFound)
	request(http.MethodGet, newLink, nil, nil, http.StatusOK)
	request(http.MethodPost, path+"/delete", nil, owner, http.StatusSeeOther)
	request(http.MethodGet, newLink, nil, nil, http.StatusNotFound)
	if summary := get("/shares", owner); shareLink.MatchString(summary) {
		t.Fatal("the share list still contained the deleted note")
	}
}
