package config

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Store provides lock-free concurrent access to the active immutable Config snapshot.
type Store struct {
	ptr atomic.Pointer[Config]
}

// NewStore initializes a Store with an initial validated configuration.
func NewStore(initial *Config) *Store {
	s := &Store{}
	s.ptr.Store(initial)
	return s
}

// Get returns the active configuration snapshot without locking.
func (s *Store) Get() *Config {
	return s.ptr.Load()
}

// Swap atomically replaces the active configuration snapshot and returns the previous one.
func (s *Store) Swap(next *Config) *Config {
	return s.ptr.Swap(next)
}

// WatchCallbacks receives notifications when hot-reload succeeds or fails.
type WatchCallbacks struct {
	Transform func(cfg *Config) error
	OnReload  func(prev, next *Config)
	OnError   func(err error)
}

// Watch monitors filePath for changes (including atomic editor renames) and updates store.
// It blocks until ctx is canceled.
func Watch(ctx context.Context, filePath string, store *Store, debounce time.Duration, cb WatchCallbacks) error {
	if debounce <= 0 {
		debounce = 100 * time.Millisecond
	}

	absPath, err := filepath.Abs(filePath)
	if err != nil {
		return fmt.Errorf("resolve config path: %w", err)
	}
	dir := filepath.Dir(absPath)
	baseName := filepath.Base(absPath)

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("create fsnotify watcher: %w", err)
	}
	defer watcher.Close()

	if err := watcher.Add(dir); err != nil {
		return fmt.Errorf("watch config directory %q: %w", dir, err)
	}

	var timer *time.Timer
	var timerCh <-chan time.Time

	resetTimer := func() {
		if timer == nil {
			timer = time.NewTimer(debounce)
		} else {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(debounce)
		}
		timerCh = timer.C
	}

	reload := func() {
		data, err := os.ReadFile(absPath)
		if err != nil {
			if cb.OnError != nil {
				cb.OnError(fmt.Errorf("read config %q: %w", absPath, err))
			}
			return
		}

		var rawCfg Config
		// Parse raw YAML first, apply CLI overrides if any, then validate & compile.
		nextCfg, err := parseWithTransform(data, cb.Transform)
		if err != nil {
			_ = rawCfg
			if cb.OnError != nil {
				cb.OnError(err)
			}
			return
		}

		prev := store.Swap(nextCfg)
		if cb.OnReload != nil {
			cb.OnReload(prev, nextCfg)
		}
	}

	for {
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return nil

		case event, ok := <-watcher.Events:
			if !ok {
				return nil
			}
			if filepath.Base(event.Name) != baseName {
				continue
			}
			if event.Has(fsnotify.Write) || event.Has(fsnotify.Create) || event.Has(fsnotify.Rename) {
				resetTimer()
			}

		case err, ok := <-watcher.Errors:
			if !ok {
				return nil
			}
			if cb.OnError != nil {
				cb.OnError(fmt.Errorf("watcher error: %w", err))
			}

		case <-timerCh:
			timerCh = nil
			reload()
		}
	}
}

// LoadFileWithTransform loads a config file, applies an optional pre-validation transform (e.g. CLI flag overrides), and validates it.
func LoadFileWithTransform(path string, transform func(*Config) error) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}
	return parseWithTransform(data, transform)
}

func parseWithTransform(data []byte, transform func(*Config) error) (*Config, error) {
	cfg, err := decodeRaw(data)
	if err != nil {
		return nil, err
	}
	if transform != nil {
		if err := transform(cfg); err != nil {
			return nil, err
		}
	}
	if err := ValidateAndCompile(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}
