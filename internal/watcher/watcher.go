package watcher

import (
	"log"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"kanbanmd/internal/store"
)

// Subscriber is notified (with a short event name) whenever board state may have changed.
type Subscriber func(event string)

// Watcher reloads the store when files under the board dir change and fans out notifications.
type Watcher struct {
	fs        *fsnotify.Watcher
	store     *store.Store
	onChange  func(string)
	mu        sync.Mutex
	subs      map[int]Subscriber
	nextID    int
	closeCh   chan struct{}
	loopDone  chan struct{}
	retargetMu sync.Mutex
}

func New(dir string, st *store.Store) (*Watcher, error) {
	return NewWithCallback(dir, st, nil)
}

func NewWithCallback(dir string, st *store.Store, fn func(string)) (*Watcher, error) {
	return NewMulti([]string{dir, filepath.Join(dir, "cards")}, st, fn)
}

// NewMulti creates a watcher that watches multiple directories.
func NewMulti(dirs []string, st *store.Store, fn func(string)) (*Watcher, error) {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	for _, d := range dirs {
		if err := fw.Add(d); err != nil {
			fw.Close()
			return nil, err
		}
	}
	loopDone := make(chan struct{})
	w := &Watcher{
		fs:       fw,
		store:    st,
		onChange: fn,
		subs:     map[int]Subscriber{},
		closeCh:  make(chan struct{}),
		loopDone: loopDone,
	}
	go w.loop(loopDone)
	return w, nil
}

func (w *Watcher) loop(done chan struct{}) {
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
		close(done)
	}()
	schedule := func(base string) {
		pending := base
		if timer != nil {
			timer.Stop()
		}
		timer = time.AfterFunc(150*time.Millisecond, func() {
			w.mu.Lock()
			onChange := w.onChange
			st := w.store
			w.mu.Unlock()
			if onChange != nil {
				onChange(pending)
			} else if err := st.Reload(); err != nil {
				log.Printf("watcher reload: %v", err)
				return
			}
			w.broadcast("reload")
		})
	}
	for {
		select {
		case <-w.closeCh:
			return
		case ev, ok := <-w.fs.Events:
			if !ok {
				return
			}
			base := filepath.Base(ev.Name)
			if strings.HasPrefix(base, ".tmp-") {
				continue
			}
			schedule(base)
		case err, ok := <-w.fs.Errors:
			if !ok {
				return
			}
			log.Printf("watcher error: %v", err)
		}
	}
}

func (w *Watcher) Retarget(dirs []string, st *store.Store) error {
	w.retargetMu.Lock()
	defer w.retargetMu.Unlock()

	oldDone := w.loopDone
	w.fs.Close()
	<-oldDone

	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	for _, d := range dirs {
		if err := fw.Add(d); err != nil {
			fw.Close()
			return err
		}
	}
	loopDone := make(chan struct{})
	w.mu.Lock()
	w.fs = fw
	w.store = st
	w.loopDone = loopDone
	w.mu.Unlock()
	go w.loop(loopDone)
	return nil
}

func (w *Watcher) Subscribe(fn Subscriber) func() {
	w.mu.Lock()
	id := w.nextID
	w.nextID++
	w.subs[id] = fn
	w.mu.Unlock()
	return func() {
		w.mu.Lock()
		delete(w.subs, id)
		w.mu.Unlock()
	}
}

func (w *Watcher) broadcast(ev string) {
	w.mu.Lock()
	subs := make([]Subscriber, 0, len(w.subs))
	for _, s := range w.subs {
		subs = append(subs, s)
	}
	w.mu.Unlock()
	for _, s := range subs {
		s(ev)
	}
}

// NotifyChange lets the HTTP layer push a reload event immediately after its own writes,
// rather than waiting for the fsnotify debounce.
func (w *Watcher) NotifyChange() { w.broadcast("reload") }

// SendEvent pushes an arbitrary SSE event to all subscribers.
func (w *Watcher) SendEvent(ev string) { w.broadcast(ev) }

func (w *Watcher) Close() error {
	select {
	case <-w.closeCh:
	default:
		close(w.closeCh)
	}
	err := w.fs.Close()
	<-w.loopDone
	return err
}
