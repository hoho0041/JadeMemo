package main

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

func (a *app) createCategory(w http.ResponseWriter, r *http.Request, signedIn user) {
	if !parseForm(w, r, 8<<10) {
		return
	}
	if owner := r.PostForm.Get("category_owner"); owner != "" && owner != strconv.FormatInt(signedIn.ID, 10) {
		http.Error(w, "登录账号已切换，请切回原账号后再创建分类。", http.StatusForbidden)
		return
	}
	name := strings.TrimSpace(r.PostForm.Get("name"))
	data := pageData{CategoryName: name}
	switch {
	case name == "":
		data.CategoryError = "请输入分类名称。"
	case !utf8.ValidString(name) || utf8.RuneCountInString(name) > 60:
		data.CategoryError = "分类名称须为 60 个字符以内的 UTF-8 文本。"
	default:
		id, err := a.store.createCategory(r.Context(), signedIn.ID, name)
		switch {
		case err == nil:
			http.Redirect(w, r, "/"+categoryQuery(id), http.StatusSeeOther)
			return
		case errors.Is(err, sql.ErrNoRows):
			data.CategoryError = "已存在同名分类。"
		default:
			serverError(w, err)
			return
		}
	}
	a.workspace(w, r, signedIn, http.StatusUnprocessableEntity, data)
}

func parseCategoryID(value string) (int64, bool) {
	id, err := strconv.ParseInt(value, 10, 64)
	return id, err == nil && id > 0
}

func categoryFilter(r *http.Request) (int64, bool) {
	value := r.URL.Query().Get("category")
	if value == "" {
		return 0, true
	}
	return parseCategoryID(value)
}

func categoryQuery(id int64) string {
	if id < 1 {
		return ""
	}
	return "?category=" + strconv.FormatInt(id, 10)
}
