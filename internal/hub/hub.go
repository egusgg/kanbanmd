package hub

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"kanbanmd/internal/store"
)

type BoardInfo struct {
	Name    string `json:"name"`
	Slug    string `json:"slug"`
	Current bool   `json:"current"`
}

type Hub struct {
	mu         sync.RWMutex
	hubDir     string
	boardsDir  string
	masterPath string
	store      *store.Store
	current    string
	boards     []BoardInfo
}

func Open(hubDir string) (*Hub, error) {
	h := &Hub{
		hubDir:     hubDir,
		boardsDir:  filepath.Join(hubDir, "boards"),
		masterPath: filepath.Join(hubDir, "master-board.md"),
	}
	if err := os.MkdirAll(h.boardsDir, 0o755); err != nil {
		return nil, err
	}
	if _, err := os.Stat(h.masterPath); os.IsNotExist(err) {
		if err := h.seed(); err != nil {
			return nil, err
		}
	}
	boards, current, err := h.parseMasterBoard()
	if err != nil {
		return nil, err
	}
	h.boards = boards
	h.current = current

	st, err := store.Open(filepath.Join(h.boardsDir, current))
	if err != nil {
		return nil, err
	}
	h.store = st
	return h, nil
}

func (h *Hub) seed() error {
	defaultDir := filepath.Join(h.boardsDir, "default")
	if err := os.MkdirAll(filepath.Join(defaultDir, "cards"), 0o755); err != nil {
		return err
	}
	master := "# Boards\n\n- [Default](boards/default/board.md) ←\n"
	return store.WriteAtomic(h.masterPath, []byte(master))
}

var boardLineRe = regexp.MustCompile(`^\s*-\s+\[([^\]]+)\]\(([^)]+)\)\s*(←)?\s*$`)

func (h *Hub) parseMasterBoard() ([]BoardInfo, string, error) {
	f, err := os.Open(h.masterPath)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()

	var boards []BoardInfo
	current := ""
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		m := boardLineRe.FindStringSubmatch(scanner.Text())
		if m == nil {
			continue
		}
		slug := ""
		if parts := strings.Split(m[2], "/"); len(parts) >= 2 {
			slug = parts[1]
		}
		isCurrent := strings.TrimSpace(m[3]) == "←"
		boards = append(boards, BoardInfo{Name: m[1], Slug: slug, Current: isCurrent})
		if isCurrent {
			current = slug
		}
	}
	if current == "" && len(boards) > 0 {
		boards[0].Current = true
		current = boards[0].Slug
	}
	return boards, current, scanner.Err()
}

func (h *Hub) serializeMasterBoard() string {
	var b strings.Builder
	b.WriteString("# Boards\n\n")
	for _, bi := range h.boards {
		m := ""
		if bi.Current {
			m = " ←"
		}
		b.WriteString(fmt.Sprintf("- [%s](boards/%s/board.md)%s\n", bi.Name, bi.Slug, m))
	}
	return b.String()
}

func (h *Hub) Store() *store.Store {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.store
}
func (h *Hub) Current() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.current
}
func (h *Hub) List() []BoardInfo {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]BoardInfo, len(h.boards))
	copy(out, h.boards)
	return out
}
func (h *Hub) HubDir() string         { return h.hubDir }
func (h *Hub) BoardsDir() string      { return h.boardsDir }
func (h *Hub) MasterPath() string     { return h.masterPath }

func (h *Hub) Create(name string) (*store.Store, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	slug := store.Slug(name)
	if slug == "" {
		return nil, fmt.Errorf("invalid board name: %q", name)
	}
	for _, b := range h.boards {
		if b.Slug == slug {
			return nil, fmt.Errorf("board %q already exists", name)
		}
	}
	boardDir := filepath.Join(h.boardsDir, slug)
	st, err := store.Open(boardDir)
	if err != nil {
		return nil, err
	}
	for i := range h.boards {
		h.boards[i].Current = false
	}
	h.boards = append(h.boards, BoardInfo{Name: name, Slug: slug, Current: true})
	h.current = slug
	h.store = st
	return st, h.writeMasterBoardLocked()
}

func (h *Hub) writeMasterBoardLocked() error {
	return store.WriteAtomic(h.masterPath, []byte(h.serializeMasterBoard()))
}

func (h *Hub) Switch(slug string) (*store.Store, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	idx := -1
	for i, b := range h.boards {
		if b.Slug == slug {
			idx = i
			break
		}
	}
	if idx == -1 {
		return nil, fmt.Errorf("board %q not found", slug)
	}
	if slug == h.current {
		return h.store, nil
	}
	boardDir := filepath.Join(h.boardsDir, slug)
	st, err := store.Open(boardDir)
	if err != nil {
		return nil, err
	}
	for i := range h.boards {
		h.boards[i].Current = h.boards[i].Slug == slug
	}
	h.current = slug
	h.store = st
	return st, h.writeMasterBoardLocked()
}

func (h *Hub) Rename(slug, newName string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	newSlug := store.Slug(newName)
	if newSlug == "" {
		return fmt.Errorf("invalid board name: %q", newName)
	}
	idx := -1
	for i, b := range h.boards {
		if b.Slug == slug {
			if b.Name == newName || b.Slug == newSlug {
				return fmt.Errorf("board %q already exists with that name", newName)
			}
			idx = i
			break
		}
	}
	if idx == -1 {
		return fmt.Errorf("board %q not found", slug)
	}
	if newSlug != slug {
		oldDir := filepath.Join(h.boardsDir, slug)
		newDir := filepath.Join(h.boardsDir, newSlug)
		if err := os.Rename(oldDir, newDir); err != nil {
			return err
		}
	}
	h.boards[idx].Name = newName
	h.boards[idx].Slug = newSlug
	if h.current == slug {
		h.current = newSlug
		newDir := filepath.Join(h.boardsDir, newSlug)
		st, err := store.Open(newDir)
		if err != nil {
			return err
		}
		h.store = st
	}
	return h.writeMasterBoardLocked()
}

func (h *Hub) Delete(slug string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if slug == h.current {
		return fmt.Errorf("cannot delete the active board, switch to another first")
	}
	idx := -1
	for i, b := range h.boards {
		if b.Slug == slug {
			idx = i
			break
		}
	}
	if idx == -1 {
		return fmt.Errorf("board %q not found", slug)
	}
	if err := os.RemoveAll(filepath.Join(h.boardsDir, slug)); err != nil {
		return err
	}
	h.boards = append(h.boards[:idx], h.boards[idx+1:]...)
	return h.writeMasterBoardLocked()
}
