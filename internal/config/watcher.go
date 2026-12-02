package config

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

const watchDebounce = 500 * time.Millisecond

// Watcher monitors deck.yaml, secrets.yaml, !include: files, and custom.css for external edits.
type Watcher struct {
	mgr       *Manager
	onCSS     func()
	watcher   *fsnotify.Watcher
	mu        sync.Mutex
	watching  map[string]bool
	cssPath   string
}

// NewWatcher creates an fsnotify watcher bound to mgr.
func NewWatcher(mgr *Manager, onCSS func()) (*Watcher, error) {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	return &Watcher{
		mgr:      mgr,
		onCSS:    onCSS,
		watcher:  fw,
		watching: map[string]bool{},
		cssPath:  filepath.Join(mgr.DataDir(), "custom.css"),
	}, nil
}

// SyncWatches updates watched file/directory targets from the current Snapshot.
func (w *Watcher) SyncWatches() {
	w.mu.Lock()
	defer w.mu.Unlock()
	targets := []string{w.mgr.DataDir(), w.mgr.MainPath(), SecretsPath(w.mgr.DataDir()), w.cssPath}
	if snap := w.mgr.Snapshot(); snap != nil {
		targets = append(targets, snap.WatchedFiles...)
	}
	for _, p := range targets {
		abs, err := filepath.Abs(p)
		if err != nil || w.watching[abs] {
			continue
		}
		if _, err := os.Stat(abs); err == nil {
			if w.watcher.Add(abs) == nil {
				w.watching[abs] = true
			}
		}
	}
}

// Run blocks until ctx is canceled, debouncing writes and handling atomic Rename saves.
func (w *Watcher) Run(ctx context.Context) {
	w.SyncWatches()
	var (
		cfgTimer *time.Timer
		cssTimer *time.Timer
	)
	triggerCfg := func() {
		if cfgTimer != nil {
			cfgTimer.Stop()
		}
		cfgTimer = time.AfterFunc(watchDebounce, func() {
			_, _ = w.mgr.Load()
			w.SyncWatches()
		})
	}
	triggerCSS := func() {
		if cssTimer != nil {
			cssTimer.Stop()
		}
		cssTimer = time.AfterFunc(watchDebounce, func() {
			if w.onCSS != nil {
				w.onCSS()
			}
		})
	}
	cssAbs, _ := filepath.Abs(w.cssPath)

	for {
		select {
		case <-ctx.Done():
			if cfgTimer != nil {
				cfgTimer.Stop()
			}
			if cssTimer != nil {
				cssTimer.Stop()
			}
			_ = w.watcher.Close()
			return
		case ev, ok := <-w.watcher.Events:
			if !ok {
				return
			}
			if ev.Has(fsnotify.Rename) || ev.Has(fsnotify.Remove) {
				// Atomic editors replace files via temp+rename; poll briefly for re-appearance.
				go w.reattachOnRename(ev.Name)
			}
			if !(ev.Has(fsnotify.Write) || ev.Has(fsnotify.Create) || ev.Has(fsnotify.Rename)) {
				continue
			}
			abs, _ := filepath.Abs(ev.Name)
			if abs == cssAbs {
				triggerCSS()
			} else if filepath.Ext(abs) == ".yaml" || filepath.Ext(abs) == ".yml" {
				triggerCfg()
			}
		case _, ok := <-w.watcher.Errors:
			if !ok {
				return
			}
		}
	}
}

func (w *Watcher) reattachOnRename(path string) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return
	}
	w.mu.Lock()
	delete(w.watching, abs)
	w.mu.Unlock()
	for i := 0; i < 10; i++ {
		if _, err := os.Stat(abs); err == nil {
			w.SyncWatches()
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
}
