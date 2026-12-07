package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"kanbanmd/internal/store"
	"kanbanmd/internal/watcher"
)

// newTestServer builds a single-board server like main.go: store on a temp
// dir, watcher, no hub.
func newTestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	w, err := watcher.New(st.Dir(), st)
	if err != nil {
		t.Fatalf("watcher.New: %v", err)
	}
	t.Cleanup(func() { w.Close() })
	return New(st, w, nil), st
}

func doReq(t *testing.T, srv *Server, method, target, contentType string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, bytes.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

var testAttachmentNameRe = regexp.MustCompile(`^[A-Z0-9]{6}\.[a-z0-9]+$`)

func uploadAttachment(t *testing.T, srv *Server, contentType string, data []byte) string {
	t.Helper()
	rec := doReq(t, srv, http.MethodPost, "/api/attachment", contentType, data)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/attachment (%s): status %d, body %q", contentType, rec.Code, rec.Body.String())
	}
	var resp struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode upload response: %v", err)
	}
	if !testAttachmentNameRe.MatchString(resp.Name) {
		t.Fatalf("name %q does not match expected format", resp.Name)
	}
	if resp.URL != "/attachments/"+resp.Name {
		t.Fatalf("url = %q, want %q", resp.URL, "/attachments/"+resp.Name)
	}
	return resp.Name
}

func TestAttachmentUploadRoundTrip(t *testing.T) {
	srv, st := newTestServer(t)
	data := []byte("\x89PNG\r\n\x1a\n fake image bytes")
	name := uploadAttachment(t, srv, "image/png", data)

	saved, err := os.ReadFile(filepath.Join(st.AttachmentsDir(), name))
	if err != nil {
		t.Fatalf("saved attachment not readable: %v", err)
	}
	if !bytes.Equal(saved, data) {
		t.Errorf("saved content mismatch: got %q, want %q", saved, data)
	}

	rec := doReq(t, srv, http.MethodGet, "/attachments/"+name, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /attachments/%s: status %d, body %q", name, rec.Code, rec.Body.String())
	}
	if got := rec.Body.Bytes(); !bytes.Equal(got, data) {
		t.Errorf("served content mismatch: got %q, want %q", got, data)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/png") {
		t.Errorf("Content-Type = %q, want image/png", ct)
	}
	// Served files are untrusted uploads: no sniffing, script-free sandbox.
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("Content-Security-Policy = %q, want it to include default-src 'none'", csp)
	}
}

func TestAttachmentExtDerivation(t *testing.T) {
	srv, _ := newTestServer(t)
	for _, tc := range []struct{ contentType, ext string }{
		{"image/png", "png"},
		{"image/jpeg", "jpg"},
		{"image/gif", "gif"},
		{"image/webp", "webp"},
		{"image/svg+xml", "svg"},
		{"image/avif", "avif"},
		{"image/x-icon", "ico"},
		{"image/bmp", "bmp"},
		// Case-insensitive with parameters stripped.
		{"Image/JPEG; charset=bogus", "jpg"},
	} {
		name := uploadAttachment(t, srv, tc.contentType, []byte("x"))
		if filepath.Ext(name) != "."+tc.ext {
			t.Errorf("Content-Type %s: ext = %q, want %q", tc.contentType, filepath.Ext(name), tc.ext)
		}
	}
}

func TestAttachmentUploadRejects(t *testing.T) {
	srv, st := newTestServer(t)

	if rec := doReq(t, srv, http.MethodPost, "/api/attachment", "text/plain", []byte("hi")); rec.Code != http.StatusBadRequest {
		t.Errorf("text/plain: status %d, want 400", rec.Code)
	}
	if rec := doReq(t, srv, http.MethodPost, "/api/attachment", "application/pdf", []byte("%PDF")); rec.Code != http.StatusBadRequest {
		t.Errorf("application/pdf: status %d, want 400", rec.Code)
	}
	// image/* but not on the allowlist (would render as HTML).
	if rec := doReq(t, srv, http.MethodPost, "/api/attachment", "image/html", []byte("<h1>x</h1>")); rec.Code != http.StatusBadRequest {
		t.Errorf("image/html: status %d, want 400", rec.Code)
	}
	if rec := doReq(t, srv, http.MethodPost, "/api/attachment", "image/heic", []byte("x")); rec.Code != http.StatusBadRequest {
		t.Errorf("image/heic: status %d, want 400", rec.Code)
	}
	// Empty body with an allowed type is still refused.
	if rec := doReq(t, srv, http.MethodPost, "/api/attachment", "image/png", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("empty body: status %d, want 400", rec.Code)
	} else if body := rec.Body.String(); !strings.Contains(body, "empty image") {
		t.Errorf("empty body: response %q, want it to mention %q", body, "empty image")
	}

	entries, err := os.ReadDir(st.AttachmentsDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("rejected uploads must not write files, found %v", entries)
	}

	// 10 MB + 1 byte must be refused with the size message, in plain text.
	big := make([]byte, 10<<20+1)
	rec := doReq(t, srv, http.MethodPost, "/api/attachment", "image/png", big)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("oversized body: status %d, want 400", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "image too large (max 10 MB)") {
		t.Errorf("oversized body: response %q, want it to mention %q", body, "image too large (max 10 MB)")
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("oversized body: Content-Type = %q, want text/plain", ct)
	}

	if rec := doReq(t, srv, http.MethodGet, "/api/attachment", "", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET /api/attachment: status %d, want 405", rec.Code)
	}
	if rec := doReq(t, srv, http.MethodPost, "/attachments/AAAAAAAA.png", "image/png", []byte("x")); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /attachments/…: status %d, want 405", rec.Code)
	}
}

func TestAttachmentNameValidation(t *testing.T) {
	srv, _ := newTestServer(t)
	name := uploadAttachment(t, srv, "image/png", []byte("x"))

	// Bad-format and path-ish names must be refused before any file access.
	for _, target := range []string{
		"/attachments/notid.png",
		"/attachments/" + name + "/x",
		"/attachments/..png",
	} {
		rec := doReq(t, srv, http.MethodGet, target, "", nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s: status %d, want 400", target, rec.Code)
		}
	}

	// Traversal: bypass mux path cleaning to exercise the handler directly.
	req := httptest.NewRequest(http.MethodGet, "/attachments/../../board.md", nil)
	rec := httptest.NewRecorder()
	srv.attachmentsHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("traversal: status %d, want 400", rec.Code)
	}

	// Well-formed name that does not exist → 404.
	rec = doReq(t, srv, http.MethodGet, "/attachments/ZZZZZZ.png", "", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("missing attachment: status %d, want 404", rec.Code)
	}
}

func TestDeleteCardCleansUpAttachments(t *testing.T) {
	srv, st := newTestServer(t)
	name := uploadAttachment(t, srv, "image/png", []byte("x"))
	path := filepath.Join(st.AttachmentsDir(), name)

	createCard := func(title string) string {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"column": "Todo", "title": title})
		rec := doReq(t, srv, http.MethodPost, "/api/card", "application/json", body)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/card %q: status %d, body %q", title, rec.Code, rec.Body.String())
		}
		var c struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(rec.Body).Decode(&c); err != nil {
			t.Fatalf("decode card: %v", err)
		}
		return c.ID
	}
	setBody := func(id, body string) {
		t.Helper()
		payload, _ := json.Marshal(map[string]string{"body": body})
		rec := doReq(t, srv, http.MethodPut, "/api/card/"+id, "application/json", payload)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT /api/card/%s: status %d, body %q", id, rec.Code, rec.Body.String())
		}
	}
	deleteCard := func(id string) {
		t.Helper()
		rec := doReq(t, srv, http.MethodDelete, "/api/card/"+id, "", nil)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("DELETE /api/card/%s: status %d, body %q", id, rec.Code, rec.Body.String())
		}
	}

	ref := "![](" + "attachments/" + name + ")"
	idA := createCard("First")
	setBody(idA, "Look: "+ref)
	idB := createCard("Second")
	setBody(idB, ref+" twice")

	// Two cards reference the file: deleting the first must keep it.
	deleteCard(idA)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("attachment should survive while card B references it: %v", err)
	}

	// Last referencing card deleted → the file is cleaned up.
	deleteCard(idB)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("attachment should be gone after last referencing card was deleted, stat err: %v", err)
	}
}

func TestDeleteCardNotFoundLeavesAttachmentsAlone(t *testing.T) {
	srv, st := newTestServer(t)
	name := uploadAttachment(t, srv, "image/png", []byte("x"))

	rec := doReq(t, srv, http.MethodDelete, "/api/card/ZZZZZZ", "", nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("DELETE unknown card: status %d, want 400", rec.Code)
	}
	if _, err := os.Stat(filepath.Join(st.AttachmentsDir(), name)); err != nil {
		t.Errorf("upload should survive a failed card delete: %v", err)
	}
}

// Guard against accidentally serving files instead of JSON bodies.
func TestUploadResponseIsJSON(t *testing.T) {
	srv, _ := newTestServer(t)
	rec := doReq(t, srv, http.MethodPost, "/api/attachment", "image/png", []byte("x"))
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	data, err := io.ReadAll(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte(`{"name":"`)) {
		t.Errorf("response body %q does not start with name field", data)
	}
}
