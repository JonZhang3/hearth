package runtime

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/JonZhang3/hearth/internal/hearthconfig"
	"github.com/google/uuid"
	"github.com/pelletier/go-toml/v2"
)

// The files in the folder of a role. All may be edited by hand.
const (
	hearthmateProfileFile      = "profile.toml"
	hearthmateInstructionsFile = "instructions.md"
	// hearthmateAvatarFile is the uploaded picture. It is missing for a role with
	// one that comes with Hearth, whose ID is in the profile.
	hearthmateAvatarFile = "avatar.png"
	// hearthmatesDeleted keeps the folders of removed roles. The desktop moves a
	// folder to the system's trash before, where it can.
	hearthmatesDeleted = ".deleted"
)

// hearthmateFolders holds the roles, each in a folder named after its ID. A folder
// stands alone: one that can't be read leaves the other roles working.
type hearthmateFolders struct {
	directory string
	avatars   AgentAvatars
}

// hearthmate is a role as its folder has it.
type hearthmate struct {
	c.AgentModel
	// order places the role in the user's list.
	order int
}

// hearthmateProfile is the layout of profile.toml.
type hearthmateProfile struct {
	Name   string             `toml:"name"`
	UseFor string             `toml:"use_for"`
	Avatar string             `toml:"avatar"`
	Model  *providerFileModel `toml:"model"`
	Order  int                `toml:"order"`
}

func newHearthmateFolders(data string) hearthmateFolders {
	return hearthmateFolders{filepath.Join(data, "hearthmates"), NewAgentAvatars(data)}
}

// ids lists the folders. What starts with a dot is not a role.
func (h hearthmateFolders) ids() []string {
	entries, _ := os.ReadDir(h.directory)
	var ids []string
	for _, entry := range entries {
		// Stat follows the links of users who keep their files elsewhere.
		if info, err := os.Stat(filepath.Join(h.directory, entry.Name())); err == nil && info.IsDir() && c.ValidAgentModelID(entry.Name()) {
			ids = append(ids, entry.Name())
		}
	}
	return ids
}

// stamp changes with any file of a role, without reading them.
func (h hearthmateFolders) stamp() string {
	var stamp strings.Builder
	for _, id := range h.ids() {
		fmt.Fprintf(&stamp, "%q", id)
		for _, name := range []string{hearthmateProfileFile, hearthmateInstructionsFile, hearthmateAvatarFile} {
			if info, err := os.Stat(filepath.Join(h.directory, id, name)); err == nil {
				fmt.Fprintf(&stamp, " %s %d %d", name, info.Size(), info.ModTime().UnixNano())
			}
		}
	}
	return stamp.String()
}

// list reads the roles in the user's order, at most limit of them. problems says
// of each folder that can't be used why.
func (h hearthmateFolders) list(limit int) (mates []hearthmate, problems []string) {
	problem := func(id string, err error) {
		problems = append(problems, filepath.Join(h.directory, id)+" — "+err.Error())
	}
	for _, id := range h.ids() {
		mate, err := h.read(id)
		if err != nil {
			problem(id, err)
			continue
		}
		mates = append(mates, mate)
	}
	// The name of a copied folder sorts after that of its original.
	slices.SortStableFunc(mates, func(a, b hearthmate) int { return cmp.Or(cmp.Compare(a.order, b.order), cmp.Compare(a.ID, b.ID)) })
	usable := []hearthmate{}
	for _, mate := range mates {
		switch {
		case mate.Name != "" && slices.ContainsFunc(usable, func(other hearthmate) bool { return strings.EqualFold(other.Name, mate.Name) }):
			problem(mate.ID, fmt.Errorf("another Hearthmate is called %q; change the name in %s", mate.Name, hearthmateProfileFile))
		case len(usable) >= limit:
			problem(mate.ID, fmt.Errorf("there can be at most %d entries", c.AgentModelLimit))
		default:
			usable = append(usable, mate)
		}
	}
	return usable, problems
}

// read checks a folder as strictly as config.toml: a misspelt key is an error.
func (h hearthmateFolders) read(id string) (hearthmate, error) {
	folder := filepath.Join(h.directory, id)
	inFile := func(name string, err error) (hearthmate, error) { return hearthmate{}, fmt.Errorf("%s: %w", name, err) }
	raw, err := hearthconfig.Read(filepath.Join(folder, hearthmateProfileFile))
	if err == nil && raw == nil {
		err = errors.New("the file is missing")
	}
	if err != nil {
		return inFile(hearthmateProfileFile, err)
	}
	var profile hearthmateProfile
	if err := toml.NewDecoder(bytes.NewReader(raw)).DisallowUnknownFields().Decode(&profile); err != nil {
		var strict *toml.StrictMissingError
		if errors.As(err, &strict) {
			err = unknownProviderSettingError(strict)
		}
		return inFile(hearthmateProfileFile, err)
	}
	instructions, err := hearthconfig.Read(filepath.Join(folder, hearthmateInstructionsFile))
	if err != nil {
		return inFile(hearthmateInstructionsFile, err)
	}
	picture, err := os.ReadFile(filepath.Join(folder, hearthmateAvatarFile))
	if err == nil {
		// Chats show the copy, also once the folder is gone.
		var saved *c.AgentAvatar
		if saved, err = h.avatars.save(picture); err == nil {
			profile.Avatar = saved.ID
		}
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return inFile(hearthmateAvatarFile, err)
	}
	encoded, err := json.Marshal(map[string]any{"id": id, "model": profile.Model.selection(), "useFor": profile.UseFor, "name": profile.Name,
		"avatar": profile.Avatar, "instructions": hearthmateInstructions(string(instructions))})
	if err != nil {
		return hearthmate{}, err
	}
	model, err := c.ParseAgentModel(encoded)
	return hearthmate{model, profile.Order}, err
}

// hearthmateInstructions is the text of an instructions file without what editors
// add around it.
func hearthmateInstructions(text string) string {
	return strings.TrimSpace(strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n"))
}

// save writes the roles that differ from current, in the order of next, and puts
// away the folders of those that are gone.
func (h hearthmateFolders) save(current []hearthmate, next []c.AgentModel) error {
	order := 0
	for _, role := range next {
		role.Instructions = hearthmateInstructions(role.Instructions)
		i := slices.IndexFunc(current, func(mate hearthmate) bool { return mate.ID == role.ID })
		if i < 0 {
			order++
			if err := h.create(hearthmate{role, order}); err != nil {
				return err
			}
			continue
		}
		// A role keeps its number while the numbers still go up.
		order = max(order+1, current[i].order)
		if order != current[i].order || !sameAgentModel(role, current[i].AgentModel) {
			if err := h.write(filepath.Join(h.directory, role.ID), current[i], hearthmate{role, order}); err != nil {
				return err
			}
		}
	}
	for _, mate := range current {
		if !slices.ContainsFunc(next, func(role c.AgentModel) bool { return role.ID == mate.ID }) {
			if err := h.remove(mate.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// create makes the folder of a new role. It gets its name once it is complete.
func (h hearthmateFolders) create(mate hearthmate) error {
	if err := os.MkdirAll(h.directory, 0o700); err != nil {
		return err
	}
	folder := filepath.Join(h.directory, mate.ID)
	if _, err := os.Lstat(folder); err == nil {
		return fmt.Errorf("%s exists but can't be used", folder)
	}
	temp, err := os.MkdirTemp(h.directory, ".new-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(temp) }()
	if err := h.write(temp, hearthmate{}, mate); err != nil {
		return err
	}
	return os.Rename(temp, folder)
}

// write changes the files of a folder from previous to next. What did not change
// keeps the user's spelling and comments.
func (h hearthmateFolders) write(folder string, previous, next hearthmate) error {
	avatar := filepath.Join(folder, hearthmateAvatarFile)
	if previous.Avatar != next.Avatar {
		picture, err := []byte(nil), os.ErrNotExist
		if c.UploadedAgentAvatar(next.Avatar) {
			picture, err = os.ReadFile(h.avatars.path(next.Avatar))
		}
		if err == nil {
			err = writeFileAtomically(avatar, picture)
		} else if errors.Is(err, os.ErrNotExist) {
			// A picture from Hearth has no file, and neither has one that is lost.
			if err = os.Remove(avatar); errors.Is(err, os.ErrNotExist) {
				err = nil
			}
		}
		if err != nil {
			return err
		}
	}
	if previous.Instructions != next.Instructions {
		path := filepath.Join(folder, hearthmateInstructionsFile)
		var err error
		if next.Instructions != "" {
			err = writeFileAtomically(path, []byte(next.Instructions+"\n"))
		} else {
			err = os.Remove(path)
		}
		if err != nil {
			return err
		}
	}
	path := filepath.Join(folder, hearthmateProfileFile)
	raw, err := hearthconfig.Read(path)
	if err != nil {
		return err
	}
	edited := raw
	for _, field := range []struct {
		key           string
		before, after any
	}{
		{"name", previous.Name, next.Name},
		{"use_for", previous.UseFor, next.UseFor},
		{"avatar", presetAgentAvatar(previous.Avatar), presetAgentAvatar(next.Avatar)},
		{"model", previous.Model, next.Model},
		{"order", previous.order, next.order},
	} {
		if reflect.DeepEqual(field.before, field.after) {
			continue
		}
		value := field.after
		if value == "" {
			value = nil
		} else if field.key == "model" {
			value = fileModel(&next.Model)
		}
		if edited, err = hearthconfig.EditValue(edited, nil, field.key, value); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	if bytes.Equal(raw, edited) {
		return nil
	}
	return hearthconfig.Write(path, raw, edited)
}

// presetAgentAvatar is the ID that belongs into a profile: an uploaded picture is a
// file beside it.
func presetAgentAvatar(id string) string {
	if c.UploadedAgentAvatar(id) {
		return ""
	}
	return id
}

// remove puts a folder away. The user may have moved it to the trash already.
func (h hearthmateFolders) remove(id string) error {
	deleted := filepath.Join(h.directory, hearthmatesDeleted)
	if err := os.MkdirAll(deleted, 0o700); err != nil {
		return err
	}
	target := filepath.Join(deleted, id)
	if _, err := os.Lstat(target); err == nil {
		target += time.Now().UTC().Format("-20060102150405.000000000")
	}
	if err := os.Rename(filepath.Join(h.directory, id), target); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// sameAgentModel compares two entries as the settings store them.
func sameAgentModel(a, b c.AgentModel) bool {
	left, errA := json.Marshal(a)
	right, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(left, right)
}

// withHearthmates reads the folders and lists their roles in the settings, before
// the entries of config.toml. One of those has a name only until the next start or
// save moves it to a folder.
func (s *ProviderSettingsStore) withHearthmates(state providerSettingsState) providerSettingsState {
	s.fileModels = state.settings.AgentModels
	if s.path == "" {
		return state
	}
	s.matesStamp = s.folders.stamp()
	var problems []string
	s.mates, problems = s.folders.list(c.AgentModelLimit - len(s.fileModels))
	state.settings.AgentModels = []c.AgentModel{}
	for _, mate := range s.mates {
		state.settings.AgentModels = append(state.settings.AgentModels, mate.AgentModel)
	}
	for _, entry := range s.fileModels {
		if existing := state.settings.FindAgentProfile(entry.Name); existing != nil {
			moved := entry
			moved.ID, moved.Instructions = existing.ID, hearthmateInstructions(entry.Instructions)
			if sameAgentModel(moved, *existing) {
				// An interrupted move left the role in both places.
				continue
			}
			entry.Name = freeAgentModelName(&state.settings, entry.Name)
		}
		state.settings.AgentModels = append(state.settings.AgentModels, entry)
	}
	state.settings.ConfigError = strings.Join(problems, "\n")
	if err := s.folders.avatars.own(state.settings.AgentModels, nil); err != nil {
		log.Printf("Record the pictures of Hearthmates: %v", err)
	}
	return state
}

// freeAgentModelName adds a number to a name that another role has.
func freeAgentModelName(settings *c.ProviderApplicationSettings, name string) string {
	runes := []rune(name)
	base := strings.TrimSpace(string(runes[:min(len(runes), c.AgentModelNameLimit-3)]))
	for i := 2; ; i++ {
		if free := fmt.Sprintf("%s %d", base, i); settings.FindAgentProfile(free) == nil {
			return free
		}
	}
}

// splitHearthmates separates the entries that have or get a folder from those that
// stay in config.toml. A name makes a role; once it has a folder, it keeps that
// also without the name.
func (s *ProviderSettingsStore) splitHearthmates(entries []c.AgentModel) (roles, rest []c.AgentModel) {
	rest = []c.AgentModel{}
	known := func(id string) bool {
		return slices.ContainsFunc(s.mates, func(mate hearthmate) bool { return mate.ID == id })
	}
	taken := func(id string) bool {
		return slices.ContainsFunc(entries, func(entry c.AgentModel) bool { return entry.ID == id })
	}
	for _, entry := range entries {
		if entry.Name == "" && !known(entry.ID) {
			entry.ID = ""
			rest = append(rest, entry)
			continue
		}
		if entry.ID == "" {
			// A client that doesn't know of IDs means the role of that name.
			for _, mate := range s.mates {
				if strings.EqualFold(mate.Name, entry.Name) && !taken(mate.ID) {
					entry.ID = mate.ID
				}
			}
			entry.ID = cmp.Or(entry.ID, uuid.NewString())
		}
		roles = append(roles, entry)
	}
	return roles, rest
}

// matesNotification returns what tells the owner that the roles differ from those
// of previous. Call it after releasing the store's lock.
func (s *ProviderSettingsStore) matesNotification(previous providerSettingsState) func() {
	if s.matesChanged == nil || slices.EqualFunc(previous.settings.AgentModels, s.state.settings.AgentModels, sameAgentModel) {
		return func() {}
	}
	return s.matesChanged
}

// migrateHearthmates moves the roles that earlier releases kept in config.toml to
// folders. It first keeps a copy of the file, and takes the roles out of it last,
// so a move that fails halfway is made again at the next start.
func (s *ProviderSettingsStore) migrateHearthmates() error {
	s.mu.Lock()
	var names []string
	for _, entry := range s.fileModels {
		if entry.Name != "" {
			names = append(names, entry.Name)
		}
	}
	usable := s.err == nil
	s.mu.Unlock()
	if len(names) == 0 || !usable {
		return nil
	}
	_, err := s.update(func(raw []byte, state providerSettingsState) ([]byte, error) {
		backup := filepath.Join(filepath.Dir(s.path), "config.before-hearthmates.toml")
		if _, err := os.Lstat(backup); errors.Is(err, os.ErrNotExist) {
			if err := writeFileAtomically(backup, raw); err != nil {
				return nil, err
			}
		}
		edited, err := s.editSettings(raw, state, state.settings)
		if err != nil {
			return nil, err
		}
		// The Chats these roles worked in know only their names.
		mates, _ := s.folders.list(c.AgentModelLimit)
		roles := make([]c.AgentModel, len(mates))
		for i, mate := range mates {
			roles[i] = mate.AgentModel
		}
		return edited, s.folders.avatars.own(roles, names)
	})
	return err
}
