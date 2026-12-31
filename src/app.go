package main

import (
	"bytes"
	"database/sql"
	"embed"
	"errors"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

//go:embed web/templates/*.html web/static/*
var webFiles embed.FS

type app struct {
	store        *store
	templates    *template.Template
	assets       fs.FS
	markdown     goldmark.Markdown
	secureCookie bool
}

type pageData struct {
	RegistrationOpen bool
	Users            []user
	Register         bool
	Username         string
	User             user
	Categories       []category
	CategoryID       int64
	CategoryQuery    string
	CategoryName     string
	CategoryError    string
	Notes            []note
	ShowingShares    bool
	SharedNotes      []note
	Note             note
	RenderedNote     template.HTML
	Editing          bool
	EditorStyleNonce string
	DraftKey         string
	Error            string
	Status           string
}

const contentSecurityPolicy = "default-src 'self'; img-src 'self' https: http: data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"

func shortDate(ms int64) string { return time.UnixMilli(ms).Format("01/02") }
func fullDate(ms int64) string  { return time.UnixMilli(ms).Format("2006年01月02日 15:04") }

func newApp(store *store, secureCookie bool) (*app, error) {
	templates, err := template.New("pages").Funcs(template.FuncMap{
		"shortDate": shortDate,
		"fullDate":  fullDate,
		"initial": func(name string) string {
			initial, _ := utf8.DecodeRuneInString(name)
			return strings.ToUpper(string(initial))
		},
	}).ParseFS(webFiles, "web/templates/*.html")
	if err != nil {
		return nil, err
	}
	assets, err := fs.Sub(webFiles, "web/static")
	if err != nil {
		return nil, err
	}
	return &app{
		store:        store,
		templates:    templates,
		assets:       assets,
		markdown:     goldmark.New(goldmark.WithExtensions(extension.GFM)),
		secureCookie: secureCookie,
	}, nil
}

func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", a.authPage(false))
	mux.HandleFunc("POST /login", a.login)
	mux.HandleFunc("GET /register", a.authPage(true))
	mux.HandleFunc("POST /register", a.register)
	mux.HandleFunc("POST /logout", a.logout)
	mux.HandleFunc("GET /admin", a.requireAdmin(a.adminPage))
	mux.HandleFunc("POST /admin/registration", a.requireAdmin(a.updateRegistration))
	mux.HandleFunc("POST /admin/users/{id}", a.requireAdmin(a.updateUser))

	mux.HandleFunc("GET /{$}", a.requireUser(a.home))
	mux.HandleFunc("POST /categories", a.requireUser(a.createCategory))
	mux.HandleFunc("GET /notes/new", a.requireUser(a.newNote))
	mux.HandleFunc("POST /notes", a.requireUser(a.saveNote))
	mux.HandleFunc("GET /notes/{id}", a.requireUser(a.editNote))
	mux.HandleFunc("POST /notes/{id}", a.requireUser(a.saveNote))
	mux.HandleFunc("POST /notes/{id}/delete", a.requireUser(a.deleteNote))
	mux.HandleFunc("POST /notes/{id}/share", a.requireUser(a.shareNote))
	mux.HandleFunc("POST /notes/{id}/unshare", a.requireUser(a.unshareNote))
	mux.HandleFunc("GET /shares", a.requireUser(a.sharesPage))
	mux.HandleFunc("GET /share/{token}", a.sharedNotePage)
	mux.HandleFunc("POST /markdown/preview", a.requireUser(a.previewMarkdown))

	mux.Handle("GET /static/", http.StripPrefix("/static", http.FileServerFS(a.assets)))
	mux.HandleFunc("GET /manifest.webmanifest", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/manifest+json")
		http.ServeFileFS(w, r, a.assets, "manifest.webmanifest")
	})
	mux.HandleFunc("GET /sw.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		http.ServeFileFS(w, r, a.assets, "sw.js")
	})

	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")

		switch {
		case strings.HasPrefix(r.URL.Path, "/static/"), r.URL.Path == "/manifest.webmanifest", r.URL.Path == "/sw.js":
			w.Header().Set("Cache-Control", "no-cache")
		default:
			w.Header().Set("Cache-Control", "no-store")
		}
		protected.ServeHTTP(w, r)
	})
}

func (a *app) requireUser(next func(http.ResponseWriter, *http.Request, user)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		signedIn, err := a.currentUser(r)
		if errors.Is(err, sql.ErrNoRows) {
			if r.URL.Path == "/markdown/preview" || (r.Method == http.MethodPost && wantsJSON(r)) {
				http.Error(w, "登录已过期，请重新登录。", http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if err != nil {
			serverError(w, err)
			return
		}
		next(w, r, signedIn)
	}
}

func (a *app) render(w http.ResponseWriter, status int, name string, data pageData) {
	var html bytes.Buffer
	if err := a.templates.ExecuteTemplate(&html, name, data); err != nil {
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	w.Write(html.Bytes())
}

func serverError(w http.ResponseWriter, err error) {
	log.Printf("request failed: %v", err)
	http.Error(w, "服务暂时不可用，请稍后重试。", http.StatusInternalServerError)
}

func parseForm(w http.ResponseWriter, r *http.Request, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := r.ParseForm(); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "提交内容过长。", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "无法读取表单。", http.StatusBadRequest)
		}
		return false
	}
	return true
}
