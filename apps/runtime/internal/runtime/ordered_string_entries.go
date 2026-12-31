package runtime

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

type orderedStringEntry struct{ Name, Value string }

// orderedStringEntries reads a JSON object of strings in Object.entries order,
// with canonical numeric keys first, so fingerprints of stored records match.
func orderedStringEntries(raw json.RawMessage) ([]orderedStringEntry, error) {
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	keys := []string{}
	values := map[string]string{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		key := token.(string)
		var value string
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		if _, exists := values[key]; !exists {
			keys = append(keys, key)
		}
		values[key] = value
	}
	// ECMAScript object enumeration places canonical array-index keys first.
	index := func(key string) (uint64, bool) {
		n, err := strconv.ParseUint(key, 10, 32)
		return n, err == nil && n < 4294967295 && strconv.FormatUint(n, 10) == key
	}
	sort.SliceStable(keys, func(i, j int) bool {
		left, l := index(keys[i])
		right, r := index(keys[j])
		if l != r {
			return l
		}
		return l && left < right
	})

	result := []orderedStringEntry{}
	for _, key := range keys {
		result = append(result, orderedStringEntry{Name: key, Value: values[key]})
	}
	return result, nil
}
