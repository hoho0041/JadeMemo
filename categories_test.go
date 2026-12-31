package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestNoteCategoriesThroughHTTP(t *testing.T) {
	request, register := newTestClient(t)
	owner := register("分类甲")
	other := register("分类乙")
	get := func(path string, session *http.Cookie) string {
		t.Helper()
		return request(http.MethodGet, path, nil, session, http.StatusOK).Body.String()
	}
	if home := get("/", owner); !strings.Contains(home, ">Default</a>") {
		t.Fatal("new account is missing Default")
	}
	request(http.MethodPost, "/categories", url.Values{"name": {"  "}}, owner, http.StatusUnprocessableEntity)
	request(http.MethodPost, "/categories", url.Values{"name": {"default"}}, owner, http.StatusUnprocessableEntity)
	form := url.Values{"name": {"  项目资料  "}}
	request(http.MethodPost, "/categories", form, nil, http.StatusSeeOther)
	created := request(http.MethodPost, "/categories", form, owner, http.StatusSeeOther)
	filter := created.Header().Get("Location")
	match := regexp.MustCompile(`^/\?category=([1-9][0-9]*)$`).FindStringSubmatch(filter)
	if len(match) != 2 {
		t.Fatalf("creation did not open the new category: %q", filter)
	}
	categoryID := match[1]
	request(http.MethodPost, "/categories", form, owner, http.StatusUnprocessableEntity)
	request(http.MethodPost, "/categories", form, other, http.StatusSeeOther)
	request(http.MethodGet, filter, nil, other, http.StatusNotFound)
	if page := get("/notes/new?category="+categoryID, owner); !strings.Contains(page, `value="`+categoryID+`" selected>项目资料</option>`) {
		t.Fatal("new note did not select the active category")
	}

	saved := request(http.MethodPost, "/notes", url.Values{"title": {"默认笔记"}}, owner, http.StatusSeeOther)
	notePath := strings.SplitN(saved.Header().Get("Location"), "?", 2)[0]
	defaultOption := regexp.MustCompile(`value="([1-9][0-9]*)" selected>Default</option>`).FindStringSubmatch(get(notePath, owner))
	if len(defaultOption) != 2 {
		t.Fatal("note with no category did not select Default")
	}
	defaultFilter := "/?category=" + defaultOption[1]
	if page := get(defaultFilter, owner); !strings.Contains(page, "默认笔记") {
		t.Fatal("new note was not listed in Default")
	}
	if page := get(filter, owner); strings.Contains(page, "默认笔记") {
		t.Fatal("the custom category showed a note from Default")
	}

	moved := url.Values{"title": {"分类笔记"}, "category_id": {categoryID}}
	request(http.MethodPost, "/notes", moved, other, http.StatusUnprocessableEntity)
	request(http.MethodPost, notePath, moved, owner, http.StatusSeeOther)
	for _, path := range []string{"/", filter} {
		if page := get(path, owner); !strings.Contains(page, "分类笔记") {
			t.Errorf("moved note is missing from %s", path)
		}
	}
	if page := get(defaultFilter, owner); strings.Contains(page, "分类笔记") {
		t.Fatal("moved note still appears in Default")
	}
	request(http.MethodPost, notePath, url.Values{"title": {"兼容旧表单"}}, owner, http.StatusSeeOther)
	if page := get(filter, owner); !strings.Contains(page, "兼容旧表单") {
		t.Fatal("saving without the category field moved an existing note")
	}
}

func TestCategorizedDraftRetry(t *testing.T) {
	request, register := newTestClientWithAccept(t, "application/json")
	owner := register("分类草稿")
	created := request(http.MethodPost, "/categories", url.Values{"name": {"工作"}}, owner, http.StatusSeeOther)
	location, err := url.Parse(created.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	categoryID := location.Query().Get("category")
	form := url.Values{"title": {"草稿"}, "draft_key": {"retry-key"}, "category_id": {categoryID}}
	save := func(path string) map[string]string {
		t.Helper()
		response := request(http.MethodPost, path, form, owner, http.StatusOK)
		var saved map[string]string
		if err := json.NewDecoder(response.Body).Decode(&saved); err != nil {
			t.Fatal(err)
		}
		return saved
	}
	first := save("/notes")
	if categoryID == "" || first["categoryId"] != categoryID {
		t.Fatalf("first save omitted its category: %+v", first)
	}
	form.Del("category_id")
	retry := save("/notes")
	if retry["path"] != first["path"] || retry["categoryId"] != categoryID {
		t.Fatalf("draft retry changed its note or category: %+v", retry)
	}
}

func TestCategoryMigrationPreservesNotes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	if _, err := legacy.Exec(baseSchema + adminMigration + draftMigration + `
		INSERT INTO users(id, username, username_key, password_salt, password_key)
		VALUES (1, 'first', 'first', x'00', x'00'), (2, 'second', 'second', x'00', x'00');
		INSERT INTO notes(id, user_id, title, body, updated_at, draft_key)
		VALUES (5, 1, 'first note', 'body one', 10, 'legacy-draft'), (6, 2, 'second note', 'body two', 20, NULL),
		       (100, 1, 'deleted note', '', 30, NULL);
		DELETE FROM notes WHERE id = 100;
	`); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	var count int
	if err := db.QueryRowContext(ctx, `
		SELECT count(*) FROM notes JOIN categories ON categories.id = notes.category_id AND categories.user_id = notes.user_id
		WHERE categories.name = 'Default' AND notes.share_token IS NULL AND
			((notes.id = 5 AND title = 'first note' AND body = 'body one' AND updated_at = 10 AND draft_key = 'legacy-draft') OR
			 (notes.id = 6 AND title = 'second note' AND body = 'body two' AND updated_at = 20 AND draft_key IS NULL))
	`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("migration preserved %d categorized notes, error: %v", count, err)
	}
	var nextID int64
	if err := db.QueryRowContext(ctx, `
		INSERT INTO notes(user_id, title, body, updated_at, category_id)
		SELECT 1, 'new note', '', 40, id FROM categories WHERE user_id = 1 AND name = 'Default'
		RETURNING id
	`).Scan(&nextID); err != nil || nextID <= 100 {
		t.Fatalf("migration reused a deleted note ID: %d, error: %v", nextID, err)
	}
}
