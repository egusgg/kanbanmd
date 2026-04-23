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
	fs      *fsnotify.Watcher
	store   *store.Store
	mu      sync.Mutex
	subs    map[int]Subscriber
	nextID  int
	closeCh chan struct{}
}

func New(dir string, st *store.Store) (*Watcher, error) {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	if err := fw.Add(dir); err != nil {
		fw.Close()
		return nil, err
	}
	_ = fw.Add(filepath.Join(dir, "cards"))

	w := &Watcher{
		fs:      fw,
		store:   st,
		subs:    map[int]Subscriber{},
		closeCh: make(chan struct{}),
	}
	go w.loop()
	return w, nil
}

func (w *Watcher) loop() {
	var timer *time.Timer
	schedule := func() {
		if timer != nil {
			timer.Stop()
		}
		timer = time.AfterFunc(150*time.Millisecond, func() {
			if err := w.store.Reload(); err != nil {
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
			schedule()
		case err, ok := <-w.fs.Errors:
			if !ok {
				return
			}
			log.Printf("watcher error: %v", err)
		}
	}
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

func (w *Watcher) Close() error {
	select {
	case <-w.closeCh:
	default:
		close(w.closeCh)
	}
	return w.fs.Close()
}
