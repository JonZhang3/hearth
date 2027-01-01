package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/JonZhang3/hearth/apps/desktop/internal/shortcuts"
	"github.com/JonZhang3/hearth/internal/hearthconfig"
)

// preferenceWriteDelay holds writes while a control is still being adjusted,
// so dragging a color does not rewrite config.toml on every move.
const preferenceWriteDelay = 500 * time.Millisecond

// conflictRetries bounds how often a write is redone after another writer,
// such as the Runtime, changed the file between reading and replacing it.
const conflictRetries = 3

// PreferenceStore keeps Current in step with config.toml (the Desktop tables),
// keybindings.json and desktop-state.json in the data directory. Current is
// owned by the UI thread. Files are read and written off it: LoadFiles reads
// in the background and ApplyReload merges the result on the UI thread.
type PreferenceStore struct {
	Current Preferences
	root    string
	report  func(error)
	// external is called off the UI thread when a write left out a value
	// edited outside Hearth, so the owner can reload and show the file's value.
	external func()

	// mu guards the waiting write, the count of edits and the problems shown.
	mu      sync.Mutex
	pending *preferenceWrite
	timer   *time.Timer
	edits   uint64
	shown   preferenceProblems

	// files guards what the files held when last read or written. Only
	// background work holds it across I/O; the UI thread only tries it.
	files        sync.Mutex
	version      uint64
	configLoaded bool
	configRaw    []byte
	configSeen   map[string]any
	configBase   map[string]configEntry
	keysLoaded   bool
	keysRaw      []byte
	keysBase     []keybinding
	stateRaw     []byte
}

type preferenceProblems struct {
	configErr, keysErr error
	config, keys       []string
}

// preferenceWrite is what the files should hold. A nil part is unchanged.
type preferenceWrite struct {
	config map[string]configEntry
	keys   []keybinding
	state  []byte
	hasKey bool
}

// OpenPreferences reads the preferences of a data directory, first moving
// those an earlier version kept in preferences.json and power-preferences.json.
func OpenPreferences(root string, report func(error)) *PreferenceStore {
	if !filepath.IsAbs(root) {
		panic("absolute preference directory required")
	}
	s := &PreferenceStore{Current: defaultPreferences(), root: root, report: report, configSeen: map[string]any{}, configBase: map[string]configEntry{}}
	if legacy, ok := readLegacyPreferences(root); ok {
		if err := s.migrate(legacy); err != nil {
			// Keep the earlier files and use their values until config.toml can
			// take them.
			s.reportError(err)
			s.shown.configErr = err
			s.Current = legacy
			s.stateRaw = stateBytes(legacy)
			return s
		}
	}
	s.loadState()
	// The window does not exist yet, so reading here blocks nothing.
	s.Reload()
	return s
}

// OnExternalEdit sets what to call, off the UI thread, when a write found a
// value edited outside Hearth and kept it.
func (s *PreferenceStore) OnExternalEdit(fn func()) { s.external = fn }

func (s *PreferenceStore) path(name string) string { return filepath.Join(s.root, name) }

func (s *PreferenceStore) reportError(err error) {
	if err != nil && s.report != nil {
		s.report(err)
	}
}

// Update publishes the edit at once and writes it after the delay. A failed
// write is reported; the edit stays published for this session.
func (s *PreferenceStore) Update(edit func(*Preferences)) {
	edit(&s.Current)
	normalizePreferences(&s.Current)
	s.mu.Lock()
	s.edits++
	s.pending = s.snapshot()
	if s.timer == nil {
		s.timer = time.AfterFunc(preferenceWriteDelay, func() { s.reportError(s.Flush()) })
	} else {
		s.timer.Reset(preferenceWriteDelay)
	}
	s.mu.Unlock()
}

// Commit writes a waiting edit now, off the UI thread, instead of after the
// delay: for a control the user has let go of.
func (s *PreferenceStore) Commit() {
	s.mu.Lock()
	waiting := s.pending != nil
	if waiting && s.timer != nil {
		s.timer.Stop()
	}
	s.mu.Unlock()
	if waiting {
		go func() { s.reportError(s.Flush()) }()
	}
}

// snapshot captures Current for a later write. Called on the UI thread.
func (s *PreferenceStore) snapshot() *preferenceWrite {
	platform := shortcuts.Current()
	return &preferenceWrite{
		config: uiConfigEntries(&s.Current),
		keys:   keybindingList(platform, s.Current.Shortcuts[platform]),
		hasKey: true,
		state:  stateBytes(s.Current),
	}
}

// Flush writes what is still waiting. It does file I/O: call it off the UI
// thread, except at exit. Close and LoadFiles call it, so nothing waiting is
// lost at exit or overwritten by a reload.
func (s *PreferenceStore) Flush() error {
	// Take the files before the snapshot, so a snapshot taken later is never
	// written before an earlier one.
	s.files.Lock()
	s.mu.Lock()
	if s.timer != nil {
		s.timer.Stop()
	}
	w := s.pending
	s.pending = nil
	s.mu.Unlock()
	if w == nil {
		s.files.Unlock()
		return nil
	}
	var errs []error
	external := false
	if w.state != nil {
		errs = append(errs, s.writeStateLocked(w.state))
	}
	if w.hasKey {
		kept, err := s.writeKeysLocked(w.keys)
		external = external || kept
		errs = append(errs, err)
	}
	if w.config != nil {
		kept, err := s.writeConfigLocked(w.config)
		external = external || kept
		if err != nil {
			errs = append(errs, err)
			// Retry with the next write or reload, unless a newer one is waiting.
			s.mu.Lock()
			if s.pending == nil {
				s.pending = &preferenceWrite{config: w.config}
			}
			s.mu.Unlock()
		}
	}
	s.files.Unlock()
	if external && s.external != nil {
		s.external()
	}
	return errors.Join(errs...)
}

// Close writes what is still waiting.
func (s *PreferenceStore) Close() {
	if s != nil {
		s.reportError(s.Flush())
	}
}

// PreferenceReload is what LoadFiles read, for ApplyReload.
type PreferenceReload struct {
	edits, version uint64
	config         *configRead
	configErr      error
	keys           *keysRead
	keysErr        error
}

// configRead holds the Desktop tables of one version of config.toml.
type configRead struct {
	raw      []byte
	values   Preferences
	seen     map[string]any
	problems []string
}

type keysRead struct {
	raw      []byte
	bindings map[shortcuts.Platform]map[string][]shortcuts.StoredBinding
	problems []string
}

// LoadFiles writes what is waiting, then reads config.toml and
// keybindings.json. It does file I/O: call it off the UI thread.
func (s *PreferenceStore) LoadFiles() *PreferenceReload {
	// Count edits before writing: one made after this is not in the files read
	// below, so ApplyReload must not replace it.
	s.mu.Lock()
	edits := s.edits
	s.mu.Unlock()
	s.reportError(s.Flush())
	s.files.Lock()
	defer s.files.Unlock()
	r := &PreferenceReload{edits: edits, version: s.version}
	r.config, r.configErr = s.readConfigLocked()
	r.keys, r.keysErr = s.readKeysLocked()
	return r
}

// ApplyReload merges what LoadFiles read into Current, on the UI thread. It
// drops a result an edit made since would be lost to, and asks for another
// read when a write changed the files meanwhile.
func (s *PreferenceStore) ApplyReload(r *PreferenceReload) (changed, again bool) {
	s.mu.Lock()
	edited := s.edits != r.edits
	s.mu.Unlock()
	if edited {
		return false, false
	}
	if !s.files.TryLock() {
		return false, true
	}
	defer s.files.Unlock()
	if s.version != r.version {
		return false, true
	}
	before := s.Current
	s.mu.Lock()
	shown := s.shown
	s.mu.Unlock()
	// A file that cannot be read keeps the last values it gave.
	shown.configErr, shown.keysErr = r.configErr, r.keysErr
	if c := r.config; c != nil {
		copyUISettings(&s.Current, &c.values)
		s.configLoaded, s.configRaw, s.configSeen = true, c.raw, c.seen
		s.configBase = uiConfigEntries(&c.values)
		shown.config = c.problems
	}
	if k := r.keys; k != nil {
		s.Current.Shortcuts = k.bindings
		s.keysLoaded, s.keysRaw = true, k.raw
		shown.keys = k.problems
	}
	normalizePreferences(&s.Current)
	if r.keys != nil {
		platform := shortcuts.Current()
		s.keysBase = keybindingList(platform, s.Current.Shortcuts[platform])
	}
	s.mu.Lock()
	s.shown = shown
	s.mu.Unlock()
	return !reflect.DeepEqual(before, s.Current), false
}

// Reload reads and applies the files at once. It does file I/O: the store
// uses it before the window exists.
func (s *PreferenceStore) Reload() bool {
	for {
		if changed, again := s.ApplyReload(s.LoadFiles()); !again {
			return changed
		}
	}
}

// PreferenceProblem is something config.toml or keybindings.json holds that
// the Desktop cannot use.
type PreferenceProblem struct {
	// File is config.toml or keybindings.json.
	File string
	// Key is the setting's dotted path, such as notifications.volume or
	// keybindings.macos; empty when the whole file cannot be read.
	Key     string
	Message string
	path    string
}

// Text names the key, or for an unreadable file its path.
func (p PreferenceProblem) Text() string {
	if p.Key == "" {
		return p.path + ": " + p.Message
	}
	return p.Key + ": " + p.Message
}

// Problems lists what config.toml or keybindings.json holds that the Desktop
// cannot use.
func (s *PreferenceStore) Problems() []PreferenceProblem {
	s.mu.Lock()
	shown := s.shown
	s.mu.Unlock()
	var list []PreferenceProblem
	add := func(file string, err error, problems []string) {
		if err != nil {
			list = append(list, PreferenceProblem{File: file, Message: err.Error(), path: s.path(file)})
		}
		for _, problem := range problems {
			key, message, _ := strings.Cut(problem, ": ")
			list = append(list, PreferenceProblem{File: file, Key: key, Message: message, path: s.path(file)})
		}
	}
	add("config.toml", shown.configErr, shown.config)
	add("keybindings.json", shown.keysErr, shown.keys)
	return list
}

// readConfigLocked reads the Desktop tables of config.toml. It returns nil
// when the file is as last applied.
func (s *PreferenceStore) readConfigLocked() (*configRead, error) {
	raw, err := hearthconfig.Read(s.path("config.toml"))
	if err != nil {
		return nil, err
	}
	if s.configLoaded && bytes.Equal(raw, s.configRaw) && (raw == nil) == (s.configRaw == nil) {
		return nil, nil
	}
	doc, err := parseConfigDocument(raw)
	if err != nil {
		return nil, err
	}
	// Start from the defaults, so a key removed from the file reads as its
	// default.
	values := defaultPreferences()
	seen, problems := readUIConfig(doc, &values)
	normalizePreferences(&values)
	return &configRead{raw, values, seen, problems}, nil
}

// copyUISettings sets the settings config.toml holds from src.
func copyUISettings(dst, src *Preferences) {
	for _, setting := range uiSettings {
		if value := setting.get(src); value != nil {
			setting.set(dst, value)
		}
	}
	dst.DefaultExternalApplicationID = src.DefaultExternalApplicationID
	dst.Appearance.Overrides = src.Appearance.Overrides
	dst.ProviderModels = src.ProviderModels
}

func (s *PreferenceStore) readKeysLocked() (*keysRead, error) {
	raw, err := hearthconfig.Read(s.path("keybindings.json"))
	if err != nil {
		return nil, err
	}
	if s.keysLoaded && bytes.Equal(raw, s.keysRaw) && (raw == nil) == (s.keysRaw == nil) {
		return nil, nil
	}
	read := &keysRead{raw: raw}
	if raw != nil {
		if read.bindings, read.problems, err = readKeybindings(raw); err != nil {
			return nil, err
		}
	}
	return read, nil
}

// writeConfigLocked changes only the keys whose value differs from what the
// file held. A key edited outside Hearth since it was read keeps that edit;
// kept reports one.
func (s *PreferenceStore) writeConfigLocked(desired map[string]configEntry) (kept bool, err error) {
	ids := maps.Clone(desired)
	for id, base := range s.configBase {
		if _, has := ids[id]; !has {
			ids[id] = configEntry{base.table, base.key, nil}
		}
	}
	var order []string
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		if !reflect.DeepEqual(ids[id].value, s.configBase[id].value) {
			order = append(order, id)
		}
	}
	// Leave the file unread when no value changed.
	if len(order) == 0 {
		return false, nil
	}
	path := s.path("config.toml")
	for range conflictRetries {
		raw, err := hearthconfig.Read(path)
		if err != nil {
			return false, err
		}
		doc, err := parseConfigDocument(raw)
		if err != nil {
			return false, err
		}
		kept = false
		edited := raw
		applied := map[string]configEntry{}
		for _, id := range order {
			want := ids[id]
			if !reflect.DeepEqual(valueAt(doc, want.table, want.key), s.configSeen[id]) {
				kept = true
				continue
			}
			if edited, err = hearthconfig.EditValue(edited, want.table, want.key, want.value); err != nil {
				return kept, fmt.Errorf("config.toml: %w", err)
			}
			applied[id] = want
		}
		if len(applied) == 0 {
			return kept, nil
		}
		if _, err := parseConfigDocument(edited); err != nil {
			return kept, err
		}
		err = hearthconfig.Write(path, raw, edited)
		if errors.Is(err, hearthconfig.ErrConflict) {
			continue
		}
		if err != nil {
			return kept, err
		}
		s.version++
		for id, entry := range applied {
			if entry.value == nil {
				delete(s.configBase, id)
				delete(s.configSeen, id)
			} else {
				s.configBase[id] = entry
				s.configSeen[id] = entry.value
			}
		}
		// The next reload still reads the file: another owner's edit, or one
		// left out above, may be in it.
		return kept, nil
	}
	return kept, hearthconfig.ErrConflict
}

// writeKeysLocked replaces this platform's group of keybindings.json. A group
// edited outside Hearth since it was read keeps that edit; kept reports one.
func (s *PreferenceStore) writeKeysLocked(list []keybinding) (kept bool, err error) {
	if reflect.DeepEqual(list, s.keysBase) {
		return false, nil
	}
	path := s.path("keybindings.json")
	platform := shortcuts.Current()
	for range conflictRetries {
		raw, err := hearthconfig.Read(path)
		if err != nil {
			return false, err
		}
		if raw != nil {
			current, _, err := readKeybindings(raw)
			if err != nil {
				return false, err
			}
			if !reflect.DeepEqual(keybindingList(platform, sanitizedGroup(current[platform], platform)), s.keysBase) {
				return true, nil
			}
		}
		data, err := replaceKeybindingGroup(raw, platform, list)
		if err != nil {
			return false, err
		}
		if data == nil {
			data = []byte("{}\n")
		}
		err = hearthconfig.Write(path, raw, data)
		if errors.Is(err, hearthconfig.ErrConflict) {
			continue
		}
		if err == nil {
			s.version++
			s.keysBase = list
		}
		return false, err
	}
	return false, hearthconfig.ErrConflict
}

func sanitizedGroup(group map[string][]shortcuts.StoredBinding, p shortcuts.Platform) map[string][]shortcuts.StoredBinding {
	if group == nil {
		return nil
	}
	return shortcuts.Store(shortcuts.Sanitize(shortcuts.Load(group), p))
}

// desktopState is what the Desktop remembers for the user. It is not meant to
// be edited by hand.
type desktopState struct {
	LastChatProvider         string                             `json:"lastChatProvider,omitempty"`
	ChatSelections           map[string]ChatSelectionPreference `json:"chatSelections,omitempty"`
	HostChatSelections       map[string]HostChatSelections      `json:"hostChatSelections,omitempty"`
	AgentModels              map[string]AgentModelPreference    `json:"agentModels,omitempty"`
	SourceDiffTabs           map[string]DiffTabPreference       `json:"sourceDiffTabs,omitempty"`
	SourceCommitDrafts       map[string]string                  `json:"sourceCommitDrafts,omitempty"`
	SidebarCollapsedProjects map[string]bool                    `json:"sidebarCollapsedProjects,omitempty"`
	HearthlingPlace          float32                            `json:"hearthlingPlace,omitempty"`
	Onboarding               bool                               `json:"onboarding,omitempty"`
	OpeningSeen              bool                               `json:"openingSeen,omitempty"`
	BackgroundNoticed        bool                               `json:"backgroundNoticed,omitempty"`
}

func stateBytes(p Preferences) []byte {
	raw, _ := json.Marshal(desktopState{p.LastChatProvider, p.ChatSelections, p.HostChatSelections, p.AgentModels, p.SourceDiffTabs, p.SourceCommitDrafts, p.SidebarCollapsedProjects, p.HearthlingPlace, p.Onboarding, p.OpeningSeen, p.BackgroundNoticed})
	return raw
}

// loadState reads each field on its own: one damaged field cannot erase
// another.
func (s *PreferenceStore) loadState() {
	raw, err := os.ReadFile(s.path("desktop-state.json"))
	if err != nil {
		return
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return
	}
	p := &s.Current
	for key, target := range map[string]any{"lastChatProvider": &p.LastChatProvider, "chatSelections": &p.ChatSelections, "hostChatSelections": &p.HostChatSelections, "agentModels": &p.AgentModels, "sourceDiffTabs": &p.SourceDiffTabs, "sourceCommitDrafts": &p.SourceCommitDrafts, "sidebarCollapsedProjects": &p.SidebarCollapsedProjects, "hearthlingPlace": &p.HearthlingPlace, "onboarding": &p.Onboarding, "openingSeen": &p.OpeningSeen, "backgroundNoticed": &p.BackgroundNoticed} {
		_ = json.Unmarshal(fields[key], target)
	}
	p.HearthlingPlace = min(1, max(0, p.HearthlingPlace))
	s.stateRaw = stateBytes(s.Current)
}

func (s *PreferenceStore) writeStateLocked(raw []byte) error {
	if bytes.Equal(raw, s.stateRaw) {
		return nil
	}
	if err := writeFileAtomic(s.path("desktop-state.json"), raw); err != nil {
		return err
	}
	s.stateRaw = raw
	return nil
}

// writeFileAtomic replaces a file whole, never leaving half of it.
func writeFileAtomic(path string, raw []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	if _, err = file.Write(raw); err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
