package main

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	sessionCookie   = "qingjian_session"
	sessionLifetime = 30 * 24 * time.Hour
	authFormLimit   = 8 << 10
)

func (a *app) authPage(register bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, err := a.currentUser(r)
		switch {
		case err == nil:
			http.Redirect(w, r, "/", http.StatusSeeOther)
		case errors.Is(err, sql.ErrNoRows):
			a.renderAuth(w, r, http.StatusOK, pageData{Register: register})
		default:
			serverError(w, err)
		}
	}
}

func (a *app) renderAuth(w http.ResponseWriter, r *http.Request, status int, data pageData) {
	open, err := a.store.registrationOpen(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	if data.Register && !open {
		a.render(w, http.StatusForbidden, "auth", pageData{})
		return
	}
	data.RegistrationOpen = open
	a.render(w, status, "auth", data)
}

func (a *app) register(w http.ResponseWriter, r *http.Request) {
	open, err := a.store.registrationOpen(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	if !open {
		a.render(w, http.StatusForbidden, "auth", pageData{})
		return
	}
	if !parseForm(w, r, authFormLimit) {
		return
	}
	username := strings.TrimSpace(r.PostForm.Get("username"))
	password := r.PostForm.Get("password")
	data := pageData{Register: true, Username: username}

	switch {
	case !validUsername(username):
		data.Error = "请使用 2–24 个字，支持字母、数字、下划线和连字符。"
	case !validPassword(password):
		data.Error = "密码长度须为 8–128 个字符。"
	}
	if data.Error != "" {
		a.render(w, http.StatusUnprocessableEntity, "auth", data)
		return
	}

	salt := make([]byte, 16)
	rand.Read(salt)
	key, err := passwordKey(password, salt)
	if err != nil {
		serverError(w, err)
		return
	}
	id, err := a.store.createUser(r.Context(), username, salt, key)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		a.render(w, http.StatusForbidden, "auth", pageData{})
	case duplicateUsername(err):
		data.Error = "该用户名已被使用。"
		a.render(w, http.StatusConflict, "auth", data)
	case err != nil:
		serverError(w, err)
	default:
		a.signIn(w, r, id)
	}
}

func (a *app) login(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r, authFormLimit) {
		return
	}
	username := strings.TrimSpace(r.PostForm.Get("username"))
	password := r.PostForm.Get("password")
	data := pageData{Username: username, Error: "用户名或密码不正确。"}
	if !validUsername(username) || !validPassword(password) {
		a.renderAuth(w, r, http.StatusUnprocessableEntity, data)
		return
	}

	id, salt, expected, err := a.store.credentials(r.Context(), username)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		salt = make([]byte, 16)
		expected = make([]byte, 32)
	case err != nil:
		serverError(w, err)
		return
	}
	key, deriveErr := passwordKey(password, salt)
	if deriveErr != nil {
		serverError(w, deriveErr)
		return
	}
	if subtle.ConstantTimeCompare(key, expected) != 1 || id == 0 {
		a.renderAuth(w, r, http.StatusUnprocessableEntity, data)
		return
	}
	a.signIn(w, r, id)
}

func (a *app) signIn(w http.ResponseWriter, r *http.Request, userID int64) {
	token := rand.Text()
	hash := sha256.Sum256([]byte(token))
	expiry := time.Now().Add(sessionLifetime)
	err := a.store.createSession(r.Context(), userID, hash[:], expiry)
	if errors.Is(err, sql.ErrNoRows) {
		a.renderAuth(w, r, http.StatusForbidden, pageData{Error: "账号已被禁用，请联系管理员。"})
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	http.SetCookie(w, a.cookie(r, token, expiry, int(sessionLifetime/time.Second)))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (a *app) currentUser(r *http.Request) (user, error) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || cookie.Value == "" {
		return user{}, sql.ErrNoRows
	}
	hash := sha256.Sum256([]byte(cookie.Value))
	return a.store.sessionUser(r.Context(), hash[:])
}

func (a *app) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		hash := sha256.Sum256([]byte(cookie.Value))
		if err := a.store.deleteSession(r.Context(), hash[:]); err != nil {
			serverError(w, err)
			return
		}
	}
	http.SetCookie(w, a.cookie(r, "", time.Unix(1, 0), -1))
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (a *app) cookie(r *http.Request, value string, expiry time.Time, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     sessionCookie,
		Value:    value,
		Path:     "/",
		Expires:  expiry,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   a.secureCookie || r.TLS != nil,
		SameSite: http.SameSiteLaxMode,
	}
}

func validUsername(name string) bool {
	length := utf8.RuneCountInString(name)
	if length < 2 || length > 24 {
		return false
	}
	for _, char := range name {
		if !unicode.IsLetter(char) && !unicode.IsDigit(char) && char != '_' && char != '-' {
			return false
		}
	}
	return true
}

func validPassword(password string) bool {
	length := utf8.RuneCountInString(password)
	return length >= 8 && length <= 128 && utf8.ValidString(password)
}

func passwordKey(password string, salt []byte) ([]byte, error) {
	return pbkdf2.Key(sha256.New, password, salt, 600_000, 32)
}
