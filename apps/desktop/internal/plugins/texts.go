package plugins

import (
	_ "embed"
	"encoding/json"
	"sync"
)

// Text is what a service says about its plugin, in one language.
type Text struct {
	Tagline  string   `json:"tagline"`
	About    string   `json:"about"`
	Examples []string `json:"examples"` // What to ask an agent.
}

// textsJSON has the texts by plugin and language. The English ones are the
// service's own words, from its plugin's or its MCP server's repository. The
// others are translations of them.
//
//go:embed texts.json
var textsJSON []byte

var texts = sync.OnceValue(func() map[string]map[string]Text {
	var all map[string]map[string]Text
	if err := json.Unmarshal(textsJSON, &all); err != nil {
		panic(err) // The file is part of the app.
	}
	return all
})

// TextOf returns a plugin's text in a language of the app, or in English if
// there is none.
func TextOf(plugin, language string) Text {
	languages := texts()[plugin]
	if text, ok := languages[language]; ok {
		return text
	}
	return languages["en"]
}
