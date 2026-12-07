package store

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Store owns board state on disk under <dir>/board.md and <dir>/cards/*.md.
type Store struct {
	mu             sync.RWMutex
	dir            string
	cardsDir       string
	attachmentsDir string
	boardPath      string
	board          *Board
	cards          map[string]*Card
}

// Open prepares the directory, seeds a starter board on first run, and loads state.
func Open(dir string) (*Store, error) {
	s := &Store{
		dir:            dir,
		cardsDir:       filepath.Join(dir, "cards"),
		attachmentsDir: filepath.Join(dir, "attachments"),
		boardPath:      filepath.Join(dir, "board.md"),
	}
	if err := os.MkdirAll(s.cardsDir, 0o755); err != nil {
		return nil, err
	}
	// Created lazily in SaveAttachment; read-only boards must still open.
	_ = os.MkdirAll(s.attachmentsDir, 0o755)
	if _, err := os.Stat(s.boardPath); os.IsNotExist(err) {
		if err := s.seed(); err != nil {
			return nil, err
		}
	}
	if err := s.Reload(); err != nil {
		return nil, err
	}
	return s, nil
}

// Dir returns the root directory (useful for logging).
func (s *Store) Dir() string { return s.dir }

// AttachmentsDir returns the directory where attachment files live.
func (s *Store) AttachmentsDir() string { return s.attachmentsDir }

func (s *Store) seed() error {
	now := time.Now().UTC()
	c1 := &Card{
		ID: NewID(), Title: "Welcome to kanbanmd", Priority: "medium",
		Created: now, Updated: now,
		Body: `Edit this card, drag it between columns, or delete it.

Everything is stored as plain markdown under ` + "`.kanbanmd/`" + `.

### Getting started
- [x] Open the app
- [ ] Create your first card
- [ ] Try editing board.md in your text editor — changes sync live
`,
	}
	c2 := &Card{
		ID: NewID(), Title: "Hand-edit board.md", Priority: "low",
		Created: now, Updated: now,
		Body: "Open `board.md` in your editor, reorder lines, and watch the UI update.\n",
	}
	for _, c := range []*Card{c1, c2} {
		c.Filename = CardFilename(c.ID, Slug(c.Title))
		if err := WriteAtomic(filepath.Join(s.cardsDir, c.Filename), c.Serialize()); err != nil {
			return err
		}
	}
	b := &Board{
		Title: "Board",
		Columns: []Column{
			{Name: "Todo", CardIDs: []string{c1.ID, c2.ID}},
			{Name: "Doing"},
			{Name: "Done"},
		},
	}
	titles := map[string]string{c1.ID: c1.Title, c2.ID: c2.Title}
	files := map[string]string{c1.ID: c1.Filename, c2.ID: c2.Filename}
	return WriteAtomic(s.boardPath, SerializeBoard(b, titles, files))
}

// Reload re-reads everything from disk.
func (s *Store) Reload() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reloadLocked()
}

func (s *Store) reloadLocked() error {
	cards := map[string]*Card{}
	entries, err := os.ReadDir(s.cardsDir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		id, _, ok := ParseCardFilename(e.Name())
		if !ok {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.cardsDir, e.Name()))
		if err != nil {
			continue
		}
		c, err := ParseCard(id, data)
		if err != nil {
			continue
		}
		c.Filename = e.Name()
		cards[id] = c
	}
	s.cards = cards

	data, err := os.ReadFile(s.boardPath)
	var board *Board
	if err == nil {
		board = ParseBoard(data)
	} else if os.IsNotExist(err) {
		board = &Board{Title: "Board"}
	} else {
		return err
	}

	seen := map[string]bool{}
	for _, col := range board.Columns {
		for _, id := range col.CardIDs {
			seen[id] = true
		}
	}
	var orphans []string
	for id := range cards {
		if !seen[id] {
			orphans = append(orphans, id)
		}
	}
	sort.Strings(orphans)
	if len(orphans) > 0 {
		if len(board.Columns) == 0 {
			board.Columns = []Column{{Name: "Todo"}}
		}
		board.Columns[0].CardIDs = append(board.Columns[0].CardIDs, orphans...)
	}
	for i := range board.Columns {
		kept := board.Columns[i].CardIDs[:0]
		for _, id := range board.Columns[i].CardIDs {
			if _, ok := cards[id]; ok {
				kept = append(kept, id)
			}
		}
		board.Columns[i].CardIDs = kept
	}
	s.board = board
	s.sweepOrphansLocked() // drop attachment files nothing references anymore
	return nil
}

// Snapshot returns a deep-ish copy of the current state.
func (s *Store) Snapshot() (*Board, map[string]*Card) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b := *s.board
	cols := make([]Column, len(b.Columns))
	for i, c := range b.Columns {
		ids := make([]string, len(c.CardIDs))
		copy(ids, c.CardIDs)
		cols[i] = Column{Name: c.Name, CardIDs: ids}
	}
	b.Columns = cols
	cards := make(map[string]*Card, len(s.cards))
	for k, v := range s.cards {
		cc := *v
		cards[k] = &cc
	}
	return &b, cards
}

func (s *Store) GetCard(id string) (*Card, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.cards[id]
	if !ok {
		return nil, false
	}
	cc := *c
	return &cc, true
}

func (s *Store) CreateCard(column, title string) (*Card, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if title == "" {
		title = "Untitled"
	}
	now := time.Now().UTC()
	id := NewID()
	for {
		if _, exists := s.cards[id]; !exists {
			break
		}
		id = NewID()
	}
	c := &Card{ID: id, Title: title, Created: now, Updated: now}
	c.Filename = CardFilename(id, Slug(title))
	if err := WriteAtomic(filepath.Join(s.cardsDir, c.Filename), c.Serialize()); err != nil {
		return nil, err
	}
	s.cards[id] = c

	idx := -1
	for i, col := range s.board.Columns {
		if col.Name == column {
			idx = i
			break
		}
	}
	if idx == -1 {
		if column == "" && len(s.board.Columns) > 0 {
			idx = 0
		} else {
			s.board.Columns = append(s.board.Columns, Column{Name: column})
			idx = len(s.board.Columns) - 1
		}
	}
	s.board.Columns[idx].CardIDs = append(s.board.Columns[idx].CardIDs, id)
	if err := s.writeBoardLocked(); err != nil {
		return nil, err
	}
	cc := *c
	return &cc, nil
}

func (s *Store) UpdateCard(id string, title, priority, body *string) (*Card, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cards[id]
	if !ok {
		return nil, fmt.Errorf("card %s not found", id)
	}
	oldFilename := c.Filename
	titleChanged := false
	if title != nil && *title != c.Title {
		c.Title = *title
		titleChanged = true
	}
	if priority != nil {
		c.Priority = *priority
	}
	if body != nil {
		c.Body = *body
	}
	c.Updated = time.Now().UTC()

	newFilename := oldFilename
	if titleChanged {
		newFilename = CardFilename(c.ID, Slug(c.Title))
	}
	if err := WriteAtomic(filepath.Join(s.cardsDir, newFilename), c.Serialize()); err != nil {
		return nil, err
	}
	if titleChanged && newFilename != oldFilename {
		_ = os.Remove(filepath.Join(s.cardsDir, oldFilename))
		c.Filename = newFilename
		if err := s.writeBoardLocked(); err != nil {
			return nil, err
		}
	}
	cc := *c
	return &cc, nil
}

func (s *Store) DeleteCard(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cards[id]
	if !ok {
		return fmt.Errorf("card %s not found", id)
	}
	refs := attachmentRefs(c.Body)
	_ = os.Remove(filepath.Join(s.cardsDir, c.Filename))
	delete(s.cards, id)
	for i := range s.board.Columns {
		kept := s.board.Columns[i].CardIDs[:0]
		for _, cid := range s.board.Columns[i].CardIDs {
			if cid != id {
				kept = append(kept, cid)
			}
		}
		s.board.Columns[i].CardIDs = kept
	}
	if err := s.writeBoardLocked(); err != nil {
		return err
	}
	// Only other cards' references can keep these alive now; best effort.
	s.cleanupAttachmentsLocked(refs)
	return nil
}

// SetLayout replaces the column structure. Card ids must exist.
func (s *Store) SetLayout(columns []Column) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	for _, col := range columns {
		for _, id := range col.CardIDs {
			if _, ok := s.cards[id]; !ok {
				return fmt.Errorf("unknown card id %s", id)
			}
			if seen[id] {
				return fmt.Errorf("duplicate card id %s", id)
			}
			seen[id] = true
		}
	}
	s.board.Columns = columns
	return s.writeBoardLocked()
}

func (s *Store) RenameColumn(oldName, newName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.board.Columns {
		if s.board.Columns[i].Name == oldName {
			s.board.Columns[i].Name = newName
			return s.writeBoardLocked()
		}
	}
	return fmt.Errorf("column %s not found", oldName)
}

func (s *Store) AddColumn(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, col := range s.board.Columns {
		if col.Name == name {
			return fmt.Errorf("column %s already exists", name)
		}
	}
	s.board.Columns = append(s.board.Columns, Column{Name: name})
	return s.writeBoardLocked()
}

func (s *Store) DeleteColumn(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i, col := range s.board.Columns {
		if col.Name == name {
			idx = i
			break
		}
	}
	if idx == -1 {
		return fmt.Errorf("column %s not found", name)
	}
	var refs []string
	for _, id := range s.board.Columns[idx].CardIDs {
		if c, ok := s.cards[id]; ok {
			refs = append(refs, attachmentRefs(c.Body)...)
			_ = os.Remove(filepath.Join(s.cardsDir, c.Filename))
			delete(s.cards, id)
		}
	}
	s.board.Columns = append(s.board.Columns[:idx], s.board.Columns[idx+1:]...)
	if err := s.writeBoardLocked(); err != nil {
		return err
	}
	// Best effort; never fails the already-successful delete.
	s.cleanupAttachmentsLocked(refs)
	return nil
}

func (s *Store) writeBoardLocked() error {
	titles := make(map[string]string, len(s.cards))
	files := make(map[string]string, len(s.cards))
	for id, c := range s.cards {
		titles[id] = c.Title
		files[id] = c.Filename
	}
	return WriteAtomic(s.boardPath, SerializeBoard(s.board, titles, files))
}

// WriteAtomic writes via temp+rename so partial writes can't corrupt the target file.
func WriteAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	_, werr := tmp.Write(data)
	serr := tmp.Sync()
	cerr := tmp.Close()
	if werr != nil {
		_ = os.Remove(tmpPath)
		return werr
	}
	if serr != nil {
		_ = os.Remove(tmpPath)
		return serr
	}
	if cerr != nil {
		_ = os.Remove(tmpPath)
		return cerr
	}
	return os.Rename(tmpPath, path)
}
