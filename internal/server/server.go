package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"kanbanmd/internal/hub"
	"kanbanmd/internal/store"
	"kanbanmd/internal/watcher"
	"kanbanmd/web"
)

// Server is the HTTP façade.
type Server struct {
	mu    sync.RWMutex
	store *store.Store
	hub   *hub.Hub
	watch *watcher.Watcher
	mux   *http.ServeMux
}

func New(st *store.Store, w *watcher.Watcher, h *hub.Hub) *Server {
	s := &Server{store: st, watch: w, hub: h, mux: http.NewServeMux()}
	s.routes()
	if h != nil {
		s.mux.HandleFunc("/api/hub/board/", s.hubBoardItemHandler)
		s.mux.HandleFunc("/api/hub/board", s.hubBoardCollectionHandler)
		s.mux.HandleFunc("/api/hub", s.hubHandler)
	}
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

func (s *Server) routes() {
	s.mux.HandleFunc("/api/board", s.boardHandler)
	s.mux.HandleFunc("/api/card", s.cardCollectionHandler)
	s.mux.HandleFunc("/api/card/", s.cardItemHandler)
	s.mux.HandleFunc("/api/column", s.columnCollectionHandler)
	s.mux.HandleFunc("/api/column/", s.columnItemHandler)
	s.mux.HandleFunc("/api/layout", s.layoutHandler)
	s.mux.HandleFunc("/api/attachment", s.attachmentHandler)
	s.mux.HandleFunc("/attachments/", s.attachmentsHandler)
	s.mux.HandleFunc("/api/events", s.eventsHandler)
	s.mux.Handle("/", http.FileServer(http.FS(web.FS())))
}

// ---- response shapes ----

type progress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

type cardSummary struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Priority string   `json:"priority"`
	Progress progress `json:"progress"`
}

type columnView struct {
	Name  string        `json:"name"`
	Cards []cardSummary `json:"cards"`
}

type boardView struct {
	Title   string       `json:"title"`
	Dir     string       `json:"dir"`
	Columns []columnView `json:"columns"`
}

// ---- handlers ----

func (s *Server) boardHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.RLock()
	st := s.store
	s.mu.RUnlock()
	b, cards := st.Snapshot()
	bv := boardView{Title: b.Title, Dir: st.Dir(), Columns: []columnView{}}
	for _, col := range b.Columns {
		cv := columnView{Name: col.Name, Cards: []cardSummary{}}
		for _, id := range col.CardIDs {
			c := cards[id]
			if c == nil {
				continue
			}
			sum := cardSummary{ID: c.ID, Title: c.Title, Priority: c.Priority}
			sum.Progress.Done, sum.Progress.Total = c.ProgressTotal()
			cv.Cards = append(cv.Cards, sum)
		}
		bv.Columns = append(bv.Columns, cv)
	}
	writeJSON(w, bv)
}

func (s *Server) cardCollectionHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Column string `json:"column"`
		Title  string `json:"title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.RLock()
	st := s.store
	s.mu.RUnlock()
	c, err := st.CreateCard(req.Column, req.Title)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, c)
}

func (s *Server) cardItemHandler(w http.ResponseWriter, r *http.Request) {
	id := strings.ToUpper(strings.TrimPrefix(r.URL.Path, "/api/card/"))
	switch r.Method {
	case http.MethodGet:
		s.mu.RLock()
		st := s.store
		s.mu.RUnlock()
		c, ok := st.GetCard(id)
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		writeJSON(w, c)
	case http.MethodPut:
		var req struct {
			Title    *string `json:"title"`
			Priority *string `json:"priority"`
			Body     *string `json:"body"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		s.mu.RLock()
		st := s.store
		s.mu.RUnlock()
		c, err := st.UpdateCard(id, req.Title, req.Priority, req.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, c)
	case http.MethodDelete:
		s.mu.RLock()
		st := s.store
		s.mu.RUnlock()
		// DeleteCard cleans up the card's attachments itself.
		if err := st.DeleteCard(id); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) columnCollectionHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.RLock()
	st := s.store
	s.mu.RUnlock()
	if err := st.AddColumn(req.Name); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func (s *Server) columnItemHandler(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimPrefix(r.URL.Path, "/api/column/")
	name, err := url.PathUnescape(raw)
	if err != nil {
		name = raw
	}
	switch r.Method {
	case http.MethodPut:
		var req struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		s.mu.RLock()
		st := s.store
		s.mu.RUnlock()
		if err := st.RenameColumn(name, req.Name); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	case http.MethodDelete:
		s.mu.RLock()
		st := s.store
		s.mu.RUnlock()
		if err := st.DeleteColumn(name); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) layoutHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Columns []struct {
			Name    string   `json:"name"`
			CardIDs []string `json:"cardIds"`
		} `json:"columns"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	cols := make([]store.Column, len(req.Columns))
	for i, c := range req.Columns {
		cols[i] = store.Column{Name: c.Name, CardIDs: c.CardIDs}
	}
	s.mu.RLock()
	st := s.store
	s.mu.RUnlock()
	if err := st.SetLayout(cols); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// ---- attachments ----

// maxAttachmentBytes caps the upload body size.
const maxAttachmentBytes = 10 << 20

// crockfordID is the character class of a 6-char Crockford base32 store.NewID.
const crockfordID = `[0-9A-HJKMNP-TV-Z]{6}`

// attachmentNameRe validates a safe attachment filename (<ID>.<ext>).
var attachmentNameRe = regexp.MustCompile(`^` + crockfordID + `\.[a-z0-9]+$`)

// attachmentTypes maps allowlisted media types to the stored file extension.
var attachmentTypes = map[string]string{
	"image/png":     "png",
	"image/jpeg":    "jpg",
	"image/gif":     "gif",
	"image/webp":    "webp",
	"image/svg+xml": "svg",
	"image/avif":    "avif",
	"image/x-icon":  "ico",
	"image/bmp":     "bmp",
}

func (s *Server) attachmentHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.RLock()
	st := s.store
	s.mu.RUnlock()
	if st == nil {
		http.Error(w, "no board loaded", http.StatusServiceUnavailable)
		return
	}
	ct := strings.ToLower(strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0]))
	ext, ok := attachmentTypes[ct]
	if !ok {
		http.Error(w, "unsupported content type: "+ct, http.StatusBadRequest)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAttachmentBytes)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			http.Error(w, "image too large (max 10 MB)", http.StatusBadRequest)
		} else {
			http.Error(w, "failed to read image", http.StatusBadRequest)
		}
		return
	}
	if len(data) == 0 {
		http.Error(w, "empty image", http.StatusBadRequest)
		return
	}
	name, err := st.SaveAttachment(ext, data)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]string{"name": name, "url": "/attachments/" + name})
}

func (s *Server) attachmentsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.RLock()
	st := s.store
	s.mu.RUnlock()
	if st == nil {
		http.Error(w, "no board loaded", http.StatusServiceUnavailable)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/attachments/")
	if !attachmentNameRe.MatchString(name) || strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		http.Error(w, "invalid attachment name", http.StatusBadRequest)
		return
	}
	// Untrusted uploads: no sniffing, and a sandbox so stored HTML/SVG
	// can't run script when opened directly.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'none'")
	// ServeFile replies 404 itself when the file does not exist.
	http.ServeFile(w, r, filepath.Join(st.AttachmentsDir(), name))
}

func (s *Server) eventsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	events := make(chan string, 16)
	unsub := s.watch.Subscribe(func(ev string) {
		select {
		case events <- ev:
		default:
		}
	})
	defer unsub()

	fmt.Fprintf(w, "event: hello\ndata: ok\n\n")
	flusher.Flush()

	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-events:
			fmt.Fprintf(w, "event: %s\ndata: ok\n\n", ev)
			flusher.Flush()
		case <-ticker.C:
			fmt.Fprintf(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// ---- hub handlers ----

func (s *Server) hubHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, map[string]any{
		"current": s.hub.Current(),
		"boards":  s.hub.List(),
		"dir":     s.hub.HubDir(),
	})
}

func (s *Server) hubBoardCollectionHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var req struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		newStore, err := s.hub.Create(req.Name)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		s.switchToBoard(newStore, s.hub.Current())
		writeJSON(w, map[string]string{"slug": s.hub.Current()})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) hubBoardItemHandler(w http.ResponseWriter, r *http.Request) {
	slug := strings.TrimPrefix(r.URL.Path, "/api/hub/board/")
	slug = strings.TrimSuffix(slug, "/")

	switch r.Method {
	case http.MethodPost:
		if strings.HasSuffix(r.URL.Path, "/switch") {
			slug = strings.TrimSuffix(slug, "/switch")
			s.switchBoard(slug, w, r)
			return
		}
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	case http.MethodPut:
		var req struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		isCurrent := slug == s.hub.Current()
		if err := s.hub.Rename(slug, req.Name); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if isCurrent {
			s.mu.Lock()
			s.store = s.hub.Store()
			boardDir := filepath.Join(s.hub.BoardsDir(), s.hub.Current())
			s.mu.Unlock()
			_ = s.watch.Retarget(
				[]string{s.hub.HubDir(), boardDir, filepath.Join(boardDir, "cards")},
				s.store,
			)
			s.watch.SendEvent("switch")
		}
		writeJSON(w, map[string]string{"slug": s.hub.Current()})
	case http.MethodDelete:
		if err := s.hub.Delete(slug); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) switchBoard(slug string, w http.ResponseWriter, r *http.Request) {
	newStore, err := s.hub.Switch(slug)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.switchToBoard(newStore, slug)
	writeJSON(w, map[string]string{"slug": slug})
}

func (s *Server) switchToBoard(newStore *store.Store, slug string) {
	s.mu.Lock()
	s.store = newStore
	s.mu.Unlock()
	boardDir := filepath.Join(s.hub.BoardsDir(), slug)
	_ = s.watch.Retarget(
		[]string{s.hub.HubDir(), boardDir, filepath.Join(boardDir, "cards")},
		newStore,
	)
	s.watch.SendEvent("switch")
}
