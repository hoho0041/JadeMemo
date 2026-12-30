package main

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
)

func (a *app) requireAdmin(next func(http.ResponseWriter, *http.Request, user)) http.HandlerFunc {
	return a.requireUser(func(w http.ResponseWriter, r *http.Request, signedIn user) {
		if !signedIn.IsAdmin {
			http.Error(w, "仅管理员可访问。", http.StatusForbidden)
			return
		}
		next(w, r, signedIn)
	})
}

func (a *app) adminPage(w http.ResponseWriter, r *http.Request, signedIn user) {
	open, err := a.store.registrationOpen(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	users, err := a.store.users(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	a.render(w, http.StatusOK, "admin", pageData{User: signedIn, Users: users, RegistrationOpen: open})
}

func parseEnabled(w http.ResponseWriter, r *http.Request) (enabled, ok bool) {
	if !parseForm(w, r, authFormLimit) {
		return false, false
	}
	switch r.PostForm.Get("enabled") {
	case "1":
		return true, true
	case "0":
		return false, true
	default:
		http.Error(w, "无效的状态。", http.StatusBadRequest)
		return false, false
	}
}

func (a *app) updateRegistration(w http.ResponseWriter, r *http.Request, _ user) {
	open, ok := parseEnabled(w, r)
	if !ok {
		return
	}
	if err := a.store.setRegistrationOpen(r.Context(), open); err != nil {
		serverError(w, err)
		return
	}
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

func (a *app) updateUser(w http.ResponseWriter, r *http.Request, signedIn user) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		http.NotFound(w, r)
		return
	}
	if id == signedIn.ID {
		http.Error(w, "不能禁用自己的管理员账号。", http.StatusForbidden)
		return
	}
	enabled, ok := parseEnabled(w, r)
	if !ok {
		return
	}
	err = a.store.setUserEnabled(r.Context(), id, enabled)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		http.NotFound(w, r)
	case err != nil:
		serverError(w, err)
	default:
		http.Redirect(w, r, "/admin#user-"+strconv.FormatInt(id, 10), http.StatusSeeOther)
	}
}
