package main

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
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
	a.workspace(w, r, signedIn, http.StatusOK, pageData{Editing: true, DraftKey: rand.Text()})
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
	data := pageData{Editing: true, Note: entry, ShowingShares: r.URL.Query().Get("from") == "shares"}
	switch query := r.URL.Query(); {
	case query.Get("saved") == "1":
		data.Status = "已保存"
	case query.Get("shared") == "1" && entry.ShareToken != "":
		data.Status = "已创建分享链接"
	case query.Get("unshared") == "1" && entry.ShareToken == "":
		data.Status = "已取消分享"
	case query.Get("share_changed") == "1":
		data.Status = "分享链接已更新，请重试"
	}
	a.workspace(w, r, signedIn, http.StatusOK, data)
}

func (a *app) workspace(w http.ResponseWriter, r *http.Request, signedIn user, status int, data pageData) {
	filterID, ok := categoryFilter(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	categories, err := a.store.categories(r.Context(), signedIn.ID)
	if err != nil {
		serverError(w, err)
		return
	}
	if filterID != 0 && !slices.ContainsFunc(categories, func(c category) bool { return c.ID == filterID }) {
		http.NotFound(w, r)
		return
	}
	if data.ShowingShares {
		data.SharedNotes, err = a.store.sharedNotes(r.Context(), signedIn.ID)
	} else {
		data.Notes, err = a.store.notes(r.Context(), signedIn.ID, filterID)
	}
	if err != nil {
		serverError(w, err)
		return
	}
	data.User = signedIn
	data.Categories = categories
	data.CategoryID = filterID
	data.CategoryQuery = categoryQuery(filterID)
	if data.Editing {
		if data.Note.CategoryID == 0 {
			data.Note.CategoryID = filterID
			if filterID == 0 && len(categories) > 0 {
				data.Note.CategoryID = categories[0].ID
			}
		}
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
	if owner := r.PostForm.Get("note_owner"); owner != "" && owner != strconv.FormatInt(signedIn.ID, 10) {
		http.Error(w, "登录账号已切换，请切回原账号后再保存。", http.StatusForbidden)
		return
	}
	entry.Title = strings.TrimSpace(r.PostForm.Get("title"))
	if entry.Title == "" {
		entry.Title = "未命名笔记"
	}
	entry.Body = strings.ReplaceAll(r.PostForm.Get("body"), "\r\n", "\n")
	draftKey := r.PostForm.Get("draft_key")
	if len(draftKey) > 64 {
		http.Error(w, "无法识别笔记草稿。", http.StatusBadRequest)
		return
	}
	data := pageData{Editing: true, Note: entry, DraftKey: draftKey}
	// An omitted category keeps the existing assignment, including on a draft retry.
	entry.CategoryID = 0
	if r.PostForm.Has("category_id") {
		if id, ok := parseCategoryID(r.PostForm.Get("category_id")); ok {
			owned, err := a.store.ownsCategory(r.Context(), signedIn.ID, id)
			if err != nil {
				serverError(w, err)
				return
			}
			if owned {
				entry.CategoryID = id
				data.Note.CategoryID = id
			}
		}
		if entry.CategoryID == 0 {
			data.Error = "请选择有效的分类。"
		}
	}
	switch {
	case !utf8.ValidString(entry.Title) || !utf8.ValidString(entry.Body):
		data.Error = "请使用 UTF-8 文本。"
	case utf8.RuneCountInString(entry.Title) > 120:
		data.Error = "标题最多 120 个字符。"
	case len(entry.Body) > maxNoteBytes:
		data.Error = "每篇笔记正文最多 256 KB。"
	}
	if data.Error != "" {
		if wantsJSON(r) {
			http.Error(w, data.Error, http.StatusUnprocessableEntity)
		} else {
			a.workspace(w, r, signedIn, http.StatusUnprocessableEntity, data)
		}
		return
	}

	var err error
	entry.UpdatedAt = time.Now().UnixMilli()
	if entry.ID == 0 {
		entry.ID, entry.CategoryID, err = a.store.createNote(r.Context(), signedIn.ID, entry, draftKey)
	} else {
		entry.CategoryID, err = a.store.updateNote(r.Context(), signedIn.ID, entry)
	}
	if !handleNoteError(w, r, err) {
		return
	}
	path := "/notes/" + strconv.FormatInt(entry.ID, 10)
	if !wantsJSON(r) {
		http.Redirect(w, r, path+noteStatusQuery(r, "saved"), http.StatusSeeOther)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(saveNoteResponse{
		Path: path, CategoryID: entry.CategoryID, Title: entry.Title, Excerpt: noteExcerpt(entry.Body),
		ShortDate: shortDate(entry.UpdatedAt), FullDate: fullDate(entry.UpdatedAt),
	})
}

type saveNoteResponse struct {
	Path       string `json:"path"`
	CategoryID int64  `json:"categoryId,string"`
	Title      string `json:"title"`
	Excerpt    string `json:"excerpt"`
	ShortDate  string `json:"shortDate"`
	FullDate   string `json:"fullDate"`
}

func wantsJSON(r *http.Request) bool { return r.Header.Get("Accept") == "application/json" }

func (a *app) deleteNote(w http.ResponseWriter, r *http.Request, signedIn user) {
	id, ok := noteID(w, r)
	if !ok {
		return
	}
	if handleNoteError(w, r, a.store.deleteNote(r.Context(), signedIn.ID, id)) {
		http.Redirect(w, r, "/"+noteStatusQuery(r, "deleted"), http.StatusSeeOther)
	}
}

func noteStatusQuery(r *http.Request, status string) string {
	id, ok := categoryFilter(r)
	if !ok || id == 0 {
		return "?" + status + "=1"
	}
	return categoryQuery(id) + "&" + status + "=1"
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
