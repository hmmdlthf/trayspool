// Tests for html_rules.h; not part of the Windows build. Run on any machine:
//   g++ -std=c++17 -Wall -Wextra -Werror -o /tmp/html_rules_test app/windows/runner/test/html_rules_test.cpp
//   /tmp/html_rules_test

#include "../html_rules.h"

#include <cstdio>
#include <string>
#include <vector>

namespace {

int failures = 0;

void Expect(bool got, bool want, const wchar_t* what) {
  if (got != want) {
    failures++;
    std::fwprintf(stderr, L"FAIL %ls: got %d, want %d\n", what, got, want);
  }
}

const std::vector<int> kPorts = {17890, 17891, 50123};
const std::wstring kPrefix = L"/7/";

bool Blocked(const wchar_t* uri) { return html_rules::Block(uri, kPorts, kPrefix); }

}  // namespace

int main() {
  // The site and other sites load.
  Expect(Blocked(L"https://shop.example/logo.png"), false, L"site https");
  Expect(Blocked(L"http://cdn.example:8080/a.css"), false, L"other site http");
  Expect(Blocked(L"data:image/png;base64,AAAA"), false, L"data");
  Expect(Blocked(L"blob:https://shop.example/1-2"), false, L"blob");
  Expect(Blocked(L"about:blank"), false, L"about:blank");

  // Other schemes, credentials and junk are refused.
  Expect(Blocked(L"file:///C:/Windows/win.ini"), true, L"file");
  Expect(Blocked(L"FILE://server/share/x"), true, L"FILE unc");
  Expect(Blocked(L"ftp://shop.example/x"), true, L"ftp");
  Expect(Blocked(L"ws://127.0.0.1:17890/"), true, L"ws");
  Expect(Blocked(L"https://user:pw@shop.example/"), true, L"userinfo");
  Expect(Blocked(L"https://user@shop.example/"), true, L"user only");
  Expect(Blocked(L"no scheme"), true, L"not a url");
  Expect(Blocked(L"https://shop.example:99999/"), true, L"bad port");
  Expect(Blocked(L"https:///nohost"), true, L"no host");

  // The bridge's ports on this computer are refused; other local ports are not.
  Expect(Blocked(L"http://127.0.0.1:17890/"), true, L"127.0.0.1:17890");
  Expect(Blocked(L"https://127.0.0.1:17891/x"), true, L"127.0.0.1:17891");
  Expect(Blocked(L"http://LOCALHOST:17890"), true, L"LOCALHOST");
  Expect(Blocked(L"http://localhost.:17890/"), true, L"localhost.");
  Expect(Blocked(L"http://a.localhost:17891/"), true, L"a.localhost");
  Expect(Blocked(L"http://[::1]:17890/"), true, L"[::1]");
  Expect(Blocked(L"http://127.1.2.3:17890/"), true, L"127/8");
  Expect(Blocked(L"http://[::ffff:7f00:1]:17890/"), true, L"v4-mapped");
  Expect(Blocked(L"http://0.0.0.0:17890/"), true, L"0.0.0.0");
  Expect(Blocked(L"http://127.0.0.1:50123/"), true, L"bound port");
  Expect(Blocked(L"http://127.0.0.1:8080/"), false, L"other local port");
  Expect(Blocked(L"http://127.0.0.1/"), false, L"local default port");
  Expect(Blocked(L"http://127.example:17890/"), false, L"127.example is a name");

  // Only the job's own folder of the page host.
  Expect(Blocked(L"https://trayspool-page.invalid/7/index.html"), false, L"own page");
  Expect(Blocked(L"https://trayspool-page.invalid/7/img/a.png"), false, L"own folder");
  Expect(Blocked(L"https://trayspool-page.invalid/8/index.html"), true, L"other job");
  Expect(Blocked(L"https://trayspool-page.invalid/70/index.html"), true, L"prefix id");
  Expect(Blocked(L"https://trayspool-page.invalid/"), true, L"page root");
  Expect(html_rules::Block(L"https://trayspool-page.invalid/7/index.html", kPorts, L""), true,
         L"no job");

  // Parse details.
  html_rules::Url u;
  Expect(html_rules::Parse(L"HTTPS://Shop.Example:8443/A?b#c", &u), true, L"parse");
  Expect(u.scheme == L"https" && u.host == L"shop.example" && u.port == 8443 &&
             u.path == L"/A?b#c",
         true, L"parse parts");
  Expect(html_rules::Parse(L"https://shop.example?q", &u), true, L"parse query");
  Expect(u.port == 443 && u.path == L"?q", true, L"default port, query path");

  if (failures == 0) {
    std::puts("html_rules: all passed");
  }
  return failures == 0 ? 0 : 1;
}
