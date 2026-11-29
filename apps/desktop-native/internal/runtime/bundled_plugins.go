package runtime

import (
	"encoding/base64"
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/JonZhang3/hearth/apps/desktop-native/internal/plugins"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// NewDefaultBundledPluginCatalog loads the plugins embedded in Hearth Native.
func NewDefaultBundledPluginCatalog() (*BundledPluginCatalog, error) {
	source := plugins.Bundled()
	directories, err := fs.ReadDir(source, ".")
	if err != nil {
		return nil, err
	}
	order := collate.New(language.English)
	var files []BundledPluginFile
	for _, directory := range directories {
		if !directory.IsDir() {
			continue
		}
		root := directory.Name()
		// Keep the serialized file order stable for existing plugin snapshots.
		for _, name := range []string{"plugin.json", "LICENSE", "UPSTREAM.md", "icon.png"} {
			file, err := readBundledPluginFile(source, path.Join(root, name))
			if err != nil {
				if name != "plugin.json" && errors.Is(err, fs.ErrNotExist) {
					continue
				}
				return nil, err
			}
			files = append(files, file)
		}
		files, err = readBundledSkillFiles(source, path.Join(root, "skills"), order, files)
		if err != nil {
			return nil, err
		}
	}
	return NewBundledPluginCatalog(files)
}

func readBundledSkillFiles(source fs.FS, directory string, order *collate.Collator, files []BundledPluginFile) ([]BundledPluginFile, error) {
	entries, err := fs.ReadDir(source, directory)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(entries, func(a, b fs.DirEntry) int { return order.CompareString(a.Name(), b.Name()) })
	for _, entry := range entries {
		name := path.Join(directory, entry.Name())
		if entry.IsDir() {
			files, err = readBundledSkillFiles(source, name, order, files)
		} else {
			var file BundledPluginFile
			file, err = readBundledPluginFile(source, name)
			files = append(files, file)
		}
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

var bundledPluginLineEndings = strings.NewReplacer("\r\n", "\n", "\r", "\n")

func readBundledPluginFile(source fs.FS, name string) (BundledPluginFile, error) {
	data, err := fs.ReadFile(source, name)
	if err != nil {
		return BundledPluginFile{}, err
	}
	var content string
	if strings.Count(name, "/") == 1 && path.Base(name) == "icon.png" {
		content = base64.StdEncoding.EncodeToString(data)
	} else {
		content = bundledPluginLineEndings.Replace(string(data))
	}
	return BundledPluginFile{Path: name, Content: content}, nil
}
