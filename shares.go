package main

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"html/template"
	"net/http"
	"strconv"
)

func (a *app) shareNote(w http.ResponseWriter, r *http.Request, signedIn user) {
	id, ok := noteID(w, r)
	if !ok {
		return
	}
	if handleNoteError(w, r, a.store.shareNote(r.Context(), signedIn.ID, id, rand.Text())) {
		http.Redirect(w, r, "/notes/"+strconv.FormatInt(id, 10)+noteStatusQuery(r, "shared"), http.StatusSeeOther)
	}
}

func (a *app) unshareNote(w http.ResponseWriter, r *http.Request, signedIn user) {
	id, ok := noteID(w, r)
	if !ok || !parseForm(w, r, authFormLimit) {
		return
	}
	token := r.PostForm.Get("share_token")
	if token == "" {
		http.Error(w, "无法识别分享链接。", http.StatusBadRequest)
		return
	}
	stillShared, err := a.store.unshareNote(r.Context(), signedIn.ID, id, token)
	if !handleNoteError(w, r, err) {
		return
	}
	status := "unshared"
	if stillShared {
		status = "share_changed"
	}
	if r.URL.Query().Get("from") == "shares" {
		http.Redirect(w, r, "/shares?"+status+"=1", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/notes/"+strconv.FormatInt(id, 10)+noteStatusQuery(r, status), http.StatusSeeOther)
}

func (a *app) sharesPage(w http.ResponseWriter, r *http.Request, signedIn user) {
	entries, err := a.store.sharedNotes(r.Context(), signedIn.ID)
	if err != nil {
		serverError(w, err)
		return
	}
	data := pageData{SharedNotes: entries}
	switch query := r.URL.Query(); {
	case query.Get("unshared") == "1":
		data.Status = "已取消分享"
	case query.Get("share_changed") == "1":
		data.Status = "分享链接已更新，请重试"
	}
	a.render(w, http.StatusOK, "shares", data)
}

func (a *app) sharedNotePage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	entry, err := a.store.sharedNote(r.Context(), r.PathValue("token"))
	if errors.Is(err, sql.ErrNoRows) {
		a.render(w, http.StatusNotFound, "shared-note", pageData{Error: "分享链接已失效或不存在。"})
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	html, err := a.renderMarkdown([]byte(entry.Body))
	if err != nil {
		serverError(w, err)
		return
	}
	a.render(w, http.StatusOK, "shared-note", pageData{Note: entry, RenderedNote: template.HTML(html)})
}
