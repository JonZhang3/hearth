#ifndef HEARTH_CEF_LANGUAGE_H_
#define HEARTH_CEF_LANGUAGE_H_

#include <map>
#include <string>

#include "include/cef_menu_model.h"
#include "include/cef_parser.h"
#include "include/cef_request_context.h"
#include "include/cef_request_context_handler.h"

namespace hearth {

class BrowserLanguage {
 public:
  bool Read(const CefString& json) {
    auto parsed = CefParseJSON(json, JSON_PARSER_RFC);
    if (!parsed || parsed->GetType() != VTYPE_DICTIONARY) return false;
    auto data = parsed->GetDictionary();
    if (data->GetString("locale").empty() ||
        data->GetString("acceptLanguages").empty()) return false;
    locale = data->GetString("locale").ToString();
    accept = data->GetString("acceptLanguages").ToString();
    menu_.clear();
    if (auto menu = data->GetDictionary("menu")) {
      CefDictionaryValue::KeyList keys;
      if (menu->GetKeys(keys)) {
        for (const auto& key : keys)
          menu_.emplace(key.ToString(), menu->GetString(key).ToString());
      }
    }
    return true;
  }

  void Apply(CefRefPtr<CefRequestContext> context) const {
    if (!context) return;
    // Chromium derives the effective list from selected languages, but also
    // exposes the effective preference to embedders and network observers.
    for (const char* key : {"intl.selected_languages", "intl.accept_languages"}) {
      if (!context->CanSetPreference(key)) continue;
      auto current = context->GetPreference(key);
      if (current && current->GetString().ToString() == accept) continue;
      auto value = CefValue::Create();
      value->SetString(accept);
      CefString error;
      context->SetPreference(key, value, error);
    }
  }

  void Update(const CefString& json,
              const std::map<std::string, CefRefPtr<CefRequestContext>>& profiles) {
    if (!Read(json)) return;
    Apply(CefRequestContext::GetGlobalContext());
    for (const auto& [profile, context] : profiles) {
      if (profile != "default") Apply(context);
    }
  }

  void LocalizeMenu(CefRefPtr<CefMenuModel> model) const {
    if (menu_.empty()) return;
    // Change only browser-owned labels. Preserve menu structure, commands,
    // renderer-provided items and spelling suggestions.
    static constexpr struct { int command; const char* key; } labels[] = {
      {MENU_ID_BACK, "back"}, {MENU_ID_FORWARD, "forward"},
      {MENU_ID_RELOAD, "reload"}, {MENU_ID_RELOAD_NOCACHE, "hardReload"},
      {MENU_ID_STOPLOAD, "stop"}, {MENU_ID_UNDO, "undo"}, {MENU_ID_REDO, "redo"},
      {MENU_ID_CUT, "cut"}, {MENU_ID_COPY, "copy"}, {MENU_ID_PASTE, "paste"},
      {MENU_ID_PASTE_MATCH_STYLE, "pasteMatchStyle"}, {MENU_ID_DELETE, "delete"},
      {MENU_ID_SELECT_ALL, "selectAll"}, {MENU_ID_FIND, "find"},
      {MENU_ID_PRINT, "print"}, {MENU_ID_VIEW_SOURCE, "viewSource"},
      {MENU_ID_NO_SPELLING_SUGGESTIONS, "noSpellingSuggestions"},
      {MENU_ID_ADD_TO_DICTIONARY, "addToDictionary"},
    };
    for (const auto& label : labels) {
      const auto value = menu_.find(label.key);
      if (value != menu_.end() && model->GetIndexOf(label.command) >= 0)
        model->SetLabel(label.command, value->second);
    }
  }

  std::string locale = "en-US";
  std::string accept = "en,en-US";

 private:
  std::map<std::string, std::string> menu_;
};

class LanguageContextHandler final : public CefRequestContextHandler {
 public:
  explicit LanguageContextHandler(const BrowserLanguage& language)
      : language_(language) {}

  void OnRequestContextInitialized(CefRefPtr<CefRequestContext> context) override {
    language_.Apply(context);
  }

 private:
  const BrowserLanguage& language_;
  IMPLEMENT_REFCOUNTING(LanguageContextHandler);
};

}  // namespace hearth
#endif
