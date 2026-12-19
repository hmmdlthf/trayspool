#ifndef RUNNER_HTML_RULES_H_
#define RUNNER_HTML_RULES_H_

// Which requests an HTML job's page may make. Standard C++ only, so it is tested on Linux:
//   g++ -std=c++17 -Wall -Wextra -Werror -o /tmp/html_rules_test app/windows/runner/test/html_rules_test.cpp
//   /tmp/html_rules_test

#include <algorithm>
#include <cwctype>
#include <string>
#include <vector>

namespace html_rules {

// The virtual host the job's markup is served from: https://trayspool-page.invalid/<id>/index.html
constexpr wchar_t kPageHost[] = L"trayspool-page.invalid";

// The parts of a URL the rules look at.
struct Url {
  std::wstring scheme;  // lower case, without ':'
  std::wstring host;    // lower case; an IPv6 literal keeps its brackets
  int port = -1;        // the default port for http and https when none is given
  std::wstring path;    // from the first '/', '?' or '#' after the host; "/" when none
  bool userinfo = false;  // a user name or password before the host
};

inline std::wstring Lower(std::wstring s) {
  for (auto& c : s) {
    c = static_cast<wchar_t>(std::towlower(static_cast<wint_t>(c)));
  }
  return s;
}

// Parses |uri| into |out|. URLs without "//" after the scheme (data:, about:) get an empty
// host. Returns false for something that is not a URL or has a bad port.
inline bool Parse(const std::wstring& uri, Url* out) {
  const size_t colon = uri.find(L':');
  if (colon == std::wstring::npos || colon == 0) {
    return false;
  }
  for (size_t i = 0; i < colon; i++) {
    const wchar_t c = uri[i];
    const bool ok = (c >= L'a' && c <= L'z') || (c >= L'A' && c <= L'Z') ||
                    (i > 0 && ((c >= L'0' && c <= L'9') || c == L'+' ||
                               c == L'-' || c == L'.'));
    if (!ok) {
      return false;
    }
  }
  Url u;
  u.scheme = Lower(uri.substr(0, colon));
  if (uri.compare(colon + 1, 2, L"//") != 0) {
    u.path = uri.substr(colon + 1);
    *out = u;
    return true;
  }
  const size_t start = colon + 3;
  const size_t end = uri.find_first_of(L"/?#", start);
  std::wstring authority = uri.substr(
      start, end == std::wstring::npos ? std::wstring::npos : end - start);
  u.path = end == std::wstring::npos ? L"/" : uri.substr(end);

  const size_t at = authority.rfind(L'@');
  if (at != std::wstring::npos) {
    u.userinfo = true;
    authority = authority.substr(at + 1);
  }
  std::wstring port;
  if (!authority.empty() && authority[0] == L'[') {
    const size_t close = authority.find(L']');
    if (close == std::wstring::npos) {
      return false;
    }
    u.host = authority.substr(0, close + 1);
    const std::wstring rest = authority.substr(close + 1);
    if (!rest.empty()) {
      if (rest[0] != L':') {
        return false;
      }
      port = rest.substr(1);
    }
  } else {
    const size_t c = authority.rfind(L':');
    u.host = authority.substr(0, c);
    if (c != std::wstring::npos) {
      port = authority.substr(c + 1);
    }
  }
  u.host = Lower(u.host);
  if (port.empty()) {
    u.port = (u.scheme == L"https" || u.scheme == L"wss") ? 443 : 80;
  } else {
    if (port.size() > 5) {
      return false;
    }
    int p = 0;
    for (const wchar_t c : port) {
      if (c < L'0' || c > L'9') {
        return false;
      }
      p = p * 10 + (c - L'0');
    }
    if (p > 65535) {
      return false;
    }
    u.port = p;
  }
  *out = u;
  return true;
}

// Whether |host| (lower case, as Parse gives it) is this computer.
inline bool IsLoopbackHost(std::wstring host) {
  while (!host.empty() && host.back() == L'.') {
    host.pop_back();
  }
  auto ends_with = [&host](const std::wstring& s) {
    return host.size() >= s.size() &&
           host.compare(host.size() - s.size(), s.size(), s) == 0;
  };
  if (host == L"localhost" || ends_with(L".localhost") || host == L"[::1]" ||
      host == L"[::]" || host == L"0.0.0.0" ||
      host.rfind(L"[::ffff:127.", 0) == 0 ||
      host.rfind(L"[::ffff:7f", 0) == 0) {
    return true;
  }
  if (host.rfind(L"127.", 0) != 0) {
    return false;
  }
  return std::all_of(host.begin(), host.end(), [](wchar_t c) {
    return (c >= L'0' && c <= L'9') || c == L'.';
  });
}

// Whether a job's page must not load |uri|: anything but http and https (data:, blob: and
// about: stay, as they reach neither the disk nor the network), a URL with a user name or
// password, this computer on one of |blocked_ports|, and any page of kPageHost outside
// |page_prefix| ("/<id>/", the job's own folder).
inline bool Block(const std::wstring& uri, const std::vector<int>& blocked_ports,
                  const std::wstring& page_prefix) {
  Url u;
  if (!Parse(uri, &u)) {
    return true;
  }
  if (u.scheme == L"data" || u.scheme == L"blob" || u.scheme == L"about") {
    return false;
  }
  if (u.scheme != L"http" && u.scheme != L"https") {
    return true;
  }
  if (u.userinfo || u.host.empty()) {
    return true;
  }
  if (IsLoopbackHost(u.host) &&
      std::find(blocked_ports.begin(), blocked_ports.end(), u.port) !=
          blocked_ports.end()) {
    return true;
  }
  if (u.host == kPageHost) {
    return page_prefix.empty() ||
           u.path.compare(0, page_prefix.size(), page_prefix) != 0;
  }
  return false;
}

}  // namespace html_rules

#endif  // RUNNER_HTML_RULES_H_
