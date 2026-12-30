package main

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

const maxNoteBytes = 256 << 10

func (a *app) home(w http.ResponseWriter, r *http.Request, signedIn user) {
	data := pageData{}
	if r.URL.Query().Get("deleted") == "1" {
		data.Status = "笔记已删除"
	}
	a.workspace(w, r, signedIn, http.StatusOK, data)
}

func (a *app) newNote(w http.ResponseWriter, r *http.Request, signedIn user) {
	a.workspace(w, r, signedIn, http.StatusOK, pageData{Editing: true})
}

func (a *app) editNote(w http.ResponseWriter, r *http.Request, signedIn user) {
	id, ok := noteID(w, r)
	if !ok {
		return
	}
	entry, err := a.store.note(r.Context(), signedIn.ID, id)
	if !handleNoteError(w, r, err) {
		return
	}
	data := pageData{Editing: true, Note: entry}
	if r.URL.Query().Get("saved") == "1" {
		data.Status = "已保存"
	}
	a.workspace(w, r, signedIn, http.StatusOK, data)
}

func (a *app) workspace(w http.ResponseWriter, r *http.Request, signedIn user, status int, data pageData) {
	entries, err := a.store.notes(r.Context(), signedIn.ID)
	if err != nil {
		serverError(w, err)
		return
	}
	data.User = signedIn
	data.Notes = entries
	if data.Editing {
		data.EditorStyleNonce = rand.Text()
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy+"; style-src 'self' 'nonce-"+data.EditorStyleNonce+"'")
	}
	a.render(w, status, "workspace", data)
}

func (a *app) saveNote(w http.ResponseWriter, r *http.Request, signedIn user) {
	var entry note
	if r.PathValue("id") != "" {
		id, ok := noteID(w, r)
		if !ok {
			return
		}
		existing, err := a.store.note(r.Context(), signedIn.ID, id)
		if !handleNoteError(w, r, err) {
			return
		}
		entry = existing
	}
	if !parseForm(w, r, 1<<20) {
		return
	}
	entry.Title = strings.TrimSpace(r.PostForm.Get("title"))
	if entry.Title == "" {
		entry.Title = "未命名笔记"
	}
	entry.Body = strings.ReplaceAll(r.PostForm.Get("body"), "\r\n", "\n")
	data := pageData{Editing: true, Note: entry}
	switch {
	case !utf8.ValidString(entry.Title) || !utf8.ValidString(entry.Body):
		data.Error = "请使用 UTF-8 文本。"
	case utf8.RuneCountInString(entry.Title) > 120:
		data.Error = "标题最多 120 个字符。"
	case len(entry.Body) > maxNoteBytes:
		data.Error = "每篇笔记正文最多 256 KB。"
	}
	if data.Error != "" {
		a.workspace(w, r, signedIn, http.StatusUnprocessableEntity, data)
		return
	}

	var err error
	if entry.ID == 0 {
		entry.ID, err = a.store.createNote(r.Context(), signedIn.ID, entry)
	} else {
		err = a.store.updateNote(r.Context(), signedIn.ID, entry)
	}
	if handleNoteError(w, r, err) {
		http.Redirect(w, r, "/notes/"+strconv.FormatInt(entry.ID, 10)+"?saved=1", http.StatusSeeOther)
	}
}

func (a *app) deleteNote(w http.ResponseWriter, r *http.Request, signedIn user) {
	id, ok := noteID(w, r)
	if !ok {
		return
	}
	if handleNoteError(w, r, a.store.deleteNote(r.Context(), signedIn.ID, id)) {
		http.Redirect(w, r, "/?deleted=1", http.StatusSeeOther)
	}
}

func (a *app) previewMarkdown(w http.ResponseWriter, r *http.Request, _ user) {
	r.Body = http.MaxBytesReader(w, r.Body, maxNoteBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "每篇笔记正文最多 256 KB。", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "无法读取笔记正文。", http.StatusBadRequest)
		}
		return
	}
	if !utf8.Valid(body) {
		http.Error(w, "请使用 UTF-8 文本。", http.StatusBadRequest)
		return
	}
	html, err := a.renderMarkdown(body)
	if err != nil {
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(html)
}

func (a *app) renderMarkdown(body []byte) ([]byte, error) {
	var html bytes.Buffer
	// Goldmark 的默认 HTML 渲染器会跳过原始 HTML 和危险 URL。
	err := a.markdown.Convert(body, &html)
	return html.Bytes(), err
}

func noteID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		http.NotFound(w, r)
		return 0, false
	}
	return id, true
}

func handleNoteError(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, sql.ErrNoRows):
		http.NotFound(w, r)
	default:
		serverError(w, err)
	}
	return false
}
