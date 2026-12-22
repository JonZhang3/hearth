#pragma once

#include <filesystem>
#include <string>
#include <system_error>

#include "include/cef_parser.h"

inline bool NamedLikePage(const std::filesystem::path& file) {
  auto extension = file.extension().u8string();
  for (auto& c : extension)
    if (c >= 'A' && c <= 'Z') c += 'a' - 'A';
  return extension == u8".html" || extension == u8".htm";
}

// LocalPage reports whether an address names a local HTML file, by its own name
// and by the file it leads to: a link named like a page can point at any file.
inline bool LocalPage(const std::string& url) {
  CefURLParts parts;
  if (url.size() > 16384 || !CefParseURL(url, parts) ||
      CefString(&parts.scheme).ToString() != "file" || !CefString(&parts.host).empty())
    return false;
  const auto encoded = CefString(&parts.path).ToString();
  if (encoded.empty() || encoded[0] != '/' || encoded.starts_with("//")) return false;
  const auto digit = [](char c) {
    if (c >= '0' && c <= '9') return c - '0';
    if (c >= 'a' && c <= 'f') return c - 'a' + 10;
    if (c >= 'A' && c <= 'F') return c - 'A' + 10;
    return -1;
  };
  // Decode every escape, as Chromium does to find the file. It refuses an
  // escaped separator, so no other file can be checked in its place.
  std::string decoded;
  for (size_t i = 0; i < encoded.size(); ++i) {
    char c = encoded[i];
    if (c == '%' && i + 2 < encoded.size() && digit(encoded[i + 1]) >= 0 && digit(encoded[i + 2]) >= 0) {
      c = static_cast<char>(digit(encoded[i + 1]) * 16 + digit(encoded[i + 2]));
      if (c == '/' || c == '\\' || c == '\0') return false;
      i += 2;
    }
    decoded += c;
  }
#if defined(OS_WIN)
  const std::filesystem::path file(CefString(decoded.substr(1)).ToWString());
#else
  const std::filesystem::path file(decoded);
#endif
  if (!NamedLikePage(file)) return false;
  std::error_code error;
  const auto target = std::filesystem::canonical(file, error);
  // A missing file has nothing to show but the browser's own error.
  if (error) return error == std::errc::no_such_file_or_directory;
  return NamedLikePage(target) && std::filesystem::is_regular_file(target, error);
}

// LocalFile reports whether an address names anything on disk.
inline bool LocalFile(const std::string& url) {
  CefURLParts parts;
  return CefParseURL(url, parts) && CefString(&parts.scheme).ToString() == "file";
}
