package main

import b "github.com/JonZhang3/hearth/apps/desktop/internal/browser"

func (d *desktop) browserLanguage() b.Language {
	tr := d.tr
	language := b.LanguageFor(tr.Locale)
	language.Menu = map[string]string{
		"back": tr.BrowserBack(), "forward": tr.BrowserForward(),
		"reload": tr.BrowserRefresh(), "hardReload": tr.BrowserHardReload(),
		"stop": tr.BrowserStop(), "undo": tr.WindowHeaderCommandsUndo(),
		"redo": tr.WindowHeaderCommandsRedo(), "cut": tr.EditorCut(),
		"copy": tr.EditorCopy(), "paste": tr.EditorPaste(),
		"pasteMatchStyle": tr.BrowserContextPasteMatchStyle(),
		"delete":          tr.CommonDelete(), "selectAll": tr.WindowHeaderCommandsSelectAll(),
		"find": tr.EditorFind(), "print": tr.BrowserContextPrint(),
		"viewSource": tr.ChatFileLinkViewSource(), "noSpellingSuggestions": tr.BrowserContextNoSpellingSuggestions(),
		"addToDictionary": tr.BrowserContextAddToDictionary(),
	}
	return language
}

func (d *desktop) syncBrowserLanguage() {
	if engine, ok := d.browser.engine.(b.LanguageUpdater); ok {
		engine.SetLanguage(d.browserLanguage())
	}
}
