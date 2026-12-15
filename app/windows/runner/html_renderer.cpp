#include "html_renderer.h"

#include <flutter/standard_method_codec.h>

#include <cstdio>
#include <filesystem>
#include <fstream>
#include <variant>

#include "html_rules.h"

using Microsoft::WRL::Callback;
using Microsoft::WRL::ComPtr;

namespace {

// The sentences the site sees (host/events.go passes exactly these on).
constexpr char kNotLoaded[] = "the page could not be loaded";
constexpr char kTooSlow[] = "the page took too long to load";
constexpr char kNotRendered[] = "the page could not be rendered";
constexpr char kNoRuntime[] =
    "html printing needs the Microsoft Edge WebView2 Runtime";
constexpr char kBusy[] = "another page is still being rendered";

// server.RendererUserAgentToken: the bridge refuses requests that carry it.
constexpr wchar_t kRendererUserAgentToken[] = L"TraySpoolRenderer/1";

constexpr wchar_t kWindowClass[] = L"TRAYSPOOL_HTML_RENDERER";
constexpr UINT_PTR kTimeoutTimer = 1;
// Posted to the hidden window to close the WebViews of finished jobs.
constexpr UINT kCloseControllers = WM_APP + 1;
constexpr int kPageWidthPx = 800;
constexpr int kPageHeightPx = 1100;

std::wstring Utf16(const std::string& s) {
  if (s.empty()) {
    return std::wstring();
  }
  const int n = ::MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, s.data(),
                                      static_cast<int>(s.size()), nullptr, 0);
  if (n <= 0) {
    return std::wstring();
  }
  std::wstring w(static_cast<size_t>(n), L'\0');
  ::MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, s.data(),
                        static_cast<int>(s.size()), w.data(), n);
  return w;
}

const flutter::EncodableValue* Field(const flutter::EncodableMap& m,
                                     const char* key) {
  auto it = m.find(flutter::EncodableValue(key));
  return it == m.end() ? nullptr : &it->second;
}

std::string StringField(const flutter::EncodableMap& m, const char* key) {
  const auto* v = Field(m, key);
  const auto* s = v ? std::get_if<std::string>(v) : nullptr;
  return s ? *s : std::string();
}

bool IntField(const flutter::EncodableValue* v, int64_t* out) {
  if (v == nullptr) {
    return false;
  }
  if (const auto* i = std::get_if<int32_t>(v)) {
    *out = *i;
    return true;
  }
  if (const auto* l = std::get_if<int64_t>(v)) {
    *out = *l;
    return true;
  }
  return false;
}

bool DoubleField(const flutter::EncodableMap& m, const char* key, double* out) {
  const auto* v = Field(m, key);
  if (v == nullptr) {
    return false;
  }
  if (const auto* d = std::get_if<double>(v)) {
    *out = *d;
    return true;
  }
  int64_t i = 0;
  if (IntField(v, &i)) {
    *out = static_cast<double>(i);
    return true;
  }
  return false;
}

bool BoolField(const flutter::EncodableMap& m, const char* key) {
  const auto* v = Field(m, key);
  const auto* b = v ? std::get_if<bool>(v) : nullptr;
  return b != nullptr && *b;
}

bool RuntimeMissing() {
  LPWSTR version = nullptr;
  const HRESULT hr =
      ::GetAvailableCoreWebView2BrowserVersionString(nullptr, &version);
  const bool missing = FAILED(hr) || version == nullptr;
  if (version != nullptr) {
    ::CoTaskMemFree(version);
  }
  return missing;
}

void Log(const std::wstring& line) {
  const std::wstring text = L"TraySpool: " + line + L"\n";
  ::OutputDebugStringW(text.c_str());
  std::fwprintf(stderr, L"%ls", text.c_str());
  std::fflush(stderr);
}

void LogHresult(const std::wstring& what, HRESULT hr) {
  wchar_t code[16];
  std::swprintf(code, 16, L"%08lX", static_cast<unsigned long>(hr));
  Log(what + L": 0x" + code);
}

}  // namespace

HtmlRenderer::HtmlRenderer(flutter::BinaryMessenger* messenger) {
  channel_ = std::make_unique<flutter::MethodChannel<flutter::EncodableValue>>(
      messenger, "trayspool/html",
      &flutter::StandardMethodCodec::GetInstance());
  channel_->SetMethodCallHandler([this](const auto& call, auto result) {
    HandleMethodCall(call, std::move(result));
  });
}

HtmlRenderer::~HtmlRenderer() {
  *alive_ = false;
  channel_->SetMethodCallHandler(nullptr);
  if (job_) {
    Finish("cancelled", "TraySpool is closing");
  }
  CloseFinishedControllers();
  environment_ = nullptr;
  if (window_ != nullptr) {
    ::DestroyWindow(window_);
  }
}

void HtmlRenderer::HandleMethodCall(
    const flutter::MethodCall<flutter::EncodableValue>& call, Result result) {
  const auto* args = std::get_if<flutter::EncodableMap>(call.arguments());
  if (call.method_name() == "render" && args != nullptr) {
    Render(*args, std::move(result));
  } else if (call.method_name() == "cancel" && args != nullptr) {
    int64_t id = 0;
    if (IntField(Field(*args, "id"), &id)) {
      Cancel(id);
    }
    result->Success();
  } else if (call.method_name() == "runtimeMissing") {
    result->Success(flutter::EncodableValue(RuntimeMissing()));
  } else {
    result->NotImplemented();
  }
}

void HtmlRenderer::Render(const flutter::EncodableMap& args, Result result) {
  if (job_) {
    result->Error("busy", kBusy);
    return;
  }
  auto job = std::make_unique<Job>();
  int64_t timeout_ms = 0;
  const std::string html = StringField(args, "html");
  const std::wstring url = Utf16(StringField(args, "url"));
  const std::wstring user_data_dir = Utf16(StringField(args, "userDataDir"));
  job->pdf_path = Utf16(StringField(args, "pdfPath"));
  job->landscape = BoolField(args, "landscape");
  if (!IntField(Field(args, "id"), &job->id) || job->id <= 0 ||
      !IntField(Field(args, "timeoutMs"), &timeout_ms) || timeout_ms <= 0 ||
      !DoubleField(args, "pageWidthIn", &job->width_in) ||
      !DoubleField(args, "pageHeightIn", &job->height_in) ||
      !DoubleField(args, "marginIn", &job->margin_in) ||
      job->pdf_path.empty() || user_data_dir.empty() ||
      html.empty() == url.empty()) {
    result->Error("args", kNotRendered);
    return;
  }
  if (const auto* ports = Field(args, "blockedPorts")) {
    if (const auto* list = std::get_if<flutter::EncodableList>(ports)) {
      for (const auto& p : *list) {
        int64_t port = 0;
        if (IntField(&p, &port)) {
          job->blocked_ports.push_back(static_cast<int>(port));
        }
      }
    }
  }
  if (job->blocked_ports.empty()) {
    job->blocked_ports = {17890, 17891};
  }
  if (RuntimeMissing()) {
    result->Error("no_runtime", kNoRuntime);
    return;
  }
  if (!EnsureWindow()) {
    result->Error("window", kNotRendered);
    return;
  }

  const std::wstring id = std::to_wstring(job->id);
  job->page_prefix = L"/" + id + L"/";
  pages_dir_ = user_data_dir + L"\\pages";
  if (!html.empty()) {
    std::error_code ec;
    const std::filesystem::path dir = std::filesystem::path(pages_dir_) / id;
    std::filesystem::remove_all(dir, ec);
    std::filesystem::create_directories(dir, ec);
    std::ofstream f(dir / L"index.html", std::ios::binary | std::ios::trunc);
    // The byte order mark makes the page UTF-8 whatever it declares.
    f << "\xEF\xBB\xBF" << html;
    f.close();
    if (ec || !f) {
      Log(L"writing the page for job " + id + L" failed");
      std::filesystem::remove_all(dir, ec);
      result->Error("write", kNotRendered);
      return;
    }
    job->page_dir = dir.wstring();
    job->navigate_to = std::wstring(L"https://") + html_rules::kPageHost +
                       job->page_prefix + L"index.html";
  } else {
    job->navigate_to = url;
  }
  job->result = std::move(result);
  job_ = std::move(job);
  ::SetTimer(window_, kTimeoutTimer, static_cast<UINT>(timeout_ms), nullptr);

  // A new WebView for each job; the timer above also covers making it.
  if (environment_) {
    CreateController();
  } else if (!creating_environment_) {
    CreateEnvironment(user_data_dir);
  }  // else: the environment being made starts this job when it is ready
}

void HtmlRenderer::Cancel(int64_t id) {
  if (IsCurrent(id)) {
    Finish("cancelled", "the page was cancelled");
  }
}

bool HtmlRenderer::IsCurrent(int64_t id) const {
  return job_ && job_->id == id;
}

bool HtmlRenderer::EnsureWindow() {
  if (window_ != nullptr) {
    return true;
  }
  HINSTANCE instance = ::GetModuleHandleW(nullptr);
  WNDCLASSEXW wc = {};
  wc.cbSize = sizeof(wc);
  wc.lpfnWndProc = WindowProc;
  wc.hInstance = instance;
  wc.lpszClassName = kWindowClass;
  ::RegisterClassExW(&wc);  // fails harmlessly when already registered
  // WS_POPUP without WS_VISIBLE, and never shown.
  window_ = ::CreateWindowExW(WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE, kWindowClass,
                              L"", WS_POPUP, 0, 0, kPageWidthPx, kPageHeightPx,
                              nullptr, nullptr, instance, nullptr);
  if (window_ == nullptr) {
    return false;
  }
  ::SetWindowLongPtrW(window_, GWLP_USERDATA, reinterpret_cast<LONG_PTR>(this));
  return true;
}

LRESULT CALLBACK HtmlRenderer::WindowProc(HWND window, UINT message,
                                          WPARAM wparam, LPARAM lparam) {
  auto* self = reinterpret_cast<HtmlRenderer*>(
      ::GetWindowLongPtrW(window, GWLP_USERDATA));
  if (message == WM_TIMER && wparam == kTimeoutTimer) {
    ::KillTimer(window, kTimeoutTimer);
    if (self != nullptr && self->job_) {
      Log(L"job " + std::to_wstring(self->job_->id) + L" took too long");
      self->Finish("timeout", kTooSlow);
    }
    return 0;
  }
  if (message == kCloseControllers) {
    if (self != nullptr) {
      self->CloseFinishedControllers();
    }
    return 0;
  }
  return ::DefWindowProcW(window, message, wparam, lparam);
}

void HtmlRenderer::CreateEnvironment(const std::wstring& user_data_dir) {
  creating_environment_ = true;
  std::weak_ptr<bool> alive = alive_;
  std::error_code ec;
  std::filesystem::create_directories(user_data_dir, ec);
  auto fail = [this](HRESULT hr) {
    creating_environment_ = false;
    environment_ = nullptr;
    LogHresult(L"starting WebView2 failed", hr);
    if (job_) {
      Finish("webview", RuntimeMissing() ? kNoRuntime : kNotRendered);
    }
  };
  const HRESULT hr = ::CreateCoreWebView2EnvironmentWithOptions(
      nullptr, user_data_dir.c_str(), nullptr,
      Callback<ICoreWebView2CreateCoreWebView2EnvironmentCompletedHandler>(
          [this, alive, fail](HRESULT result,
                              ICoreWebView2Environment* env) -> HRESULT {
            if (alive.expired()) {
              return S_OK;
            }
            if (FAILED(result) || env == nullptr) {
              fail(result);
              return S_OK;
            }
            environment_ = env;
            creating_environment_ = false;
            if (job_) {
              CreateController();
            }
            return S_OK;
          })
          .Get());
  if (FAILED(hr)) {
    fail(hr);
  }
}

void HtmlRenderer::CreateController() {
  // The last job's WebView is closed before this one exists, so nothing it does on the way out
  // lands after this job's clear.
  CloseFinishedControllers();
  const int64_t id = job_->id;
  std::weak_ptr<bool> alive = alive_;
  const HRESULT hr = environment_->CreateCoreWebView2Controller(
      window_,
      Callback<ICoreWebView2CreateCoreWebView2ControllerCompletedHandler>(
          [this, alive, id](HRESULT result,
                            ICoreWebView2Controller* controller) -> HRESULT {
            if (alive.expired() || !IsCurrent(id)) {
              // The job ended (timeout, cancel) while its WebView was being made.
              if (controller != nullptr) {
                controller->Close();
              }
              return S_OK;
            }
            if (FAILED(result) || controller == nullptr) {
              LogHresult(L"making the WebView failed", result);
              Finish("webview", kNotRendered);
              return S_OK;
            }
            job_->controller = controller;
            if (!ConfigureWebView(id)) {
              Log(L"setting up the WebView failed");
              Finish("webview", kNotRendered);
              return S_OK;
            }
            ClearThenNavigate();
            return S_OK;
          })
          .Get());
  if (FAILED(hr)) {
    LogHresult(L"making the WebView failed", hr);
    Finish("webview", kNotRendered);
  }
}

bool HtmlRenderer::ConfigureWebView(int64_t id) {
  Job& job = *job_;
  ComPtr<ICoreWebView2> webview;
  if (FAILED(job.controller->get_CoreWebView2(&webview)) || !webview) {
    return false;
  }
  job.controller->put_IsVisible(FALSE);
  job.controller->put_Bounds(RECT{0, 0, kPageWidthPx, kPageHeightPx});

  ComPtr<ICoreWebView2Settings> settings;
  if (FAILED(webview->get_Settings(&settings)) || !settings) {
    return false;
  }
  settings->put_IsScriptEnabled(TRUE);
  settings->put_AreDefaultScriptDialogsEnabled(FALSE);
  settings->put_AreDevToolsEnabled(FALSE);
  settings->put_AreDefaultContextMenusEnabled(FALSE);
  settings->put_IsStatusBarEnabled(FALSE);
  settings->put_IsWebMessageEnabled(FALSE);
  // The bridge refuses every request carrying this token, so a printed page can never use it
  // (WebSockets never reach the request filter below). Never render without it.
  ComPtr<ICoreWebView2Settings2> settings2;
  LPWSTR raw_agent = nullptr;
  if (FAILED(settings.As(&settings2)) ||
      FAILED(settings2->get_UserAgent(&raw_agent)) || raw_agent == nullptr) {
    return false;
  }
  const std::wstring agent =
      std::wstring(raw_agent) + L" " + kRendererUserAgentToken;
  ::CoTaskMemFree(raw_agent);
  if (FAILED(settings2->put_UserAgent(agent.c_str()))) {
    return false;
  }
  ComPtr<ICoreWebView2_13> webview13;
  if (FAILED(webview.As(&webview13)) ||
      FAILED(webview13->get_Profile(&job.profile)) || !job.profile) {
    return false;
  }

  // The job's markup is served from its folder under pages\ on the virtual host.
  ComPtr<ICoreWebView2_3> webview3;
  std::error_code ec;
  std::filesystem::create_directories(pages_dir_, ec);
  if (FAILED(webview.As(&webview3)) ||
      FAILED(webview3->SetVirtualHostNameToFolderMapping(
          html_rules::kPageHost, pages_dir_.c_str(),
          COREWEBVIEW2_HOST_RESOURCE_ACCESS_KIND_DENY))) {
    return false;
  }

  // Every request, from every frame where the runtime allows it.
  ComPtr<ICoreWebView2_22> webview22;
  HRESULT filtered = E_NOINTERFACE;
  if (SUCCEEDED(webview.As(&webview22))) {
    filtered = webview22->AddWebResourceRequestedFilterWithRequestSourceKinds(
        L"*", COREWEBVIEW2_WEB_RESOURCE_CONTEXT_ALL,
        COREWEBVIEW2_WEB_RESOURCE_REQUEST_SOURCE_KINDS_ALL);
  }
  if (FAILED(filtered)) {
    filtered = webview->AddWebResourceRequestedFilter(
        L"*", COREWEBVIEW2_WEB_RESOURCE_CONTEXT_ALL);
  }
  if (FAILED(filtered)) {
    return false;  // never render without the filter
  }

  // Each handler belongs to job |id|: once that job has ended, a late event from its WebView
  // is refused (requests, navigations) or ignored.
  std::weak_ptr<bool> alive = alive_;
  EventRegistrationToken token;
  if (FAILED(webview->add_WebResourceRequested(
          Callback<ICoreWebView2WebResourceRequestedEventHandler>(
              [this, alive, id](ICoreWebView2*,
                                ICoreWebView2WebResourceRequestedEventArgs* args)
                  -> HRESULT {
                if (!alive.expired()) {
                  OnWebResourceRequested(id, args);
                }
                return S_OK;
              })
              .Get(),
          &token))) {
    return false;
  }
  webview->add_NavigationStarting(
      Callback<ICoreWebView2NavigationStartingEventHandler>(
          [this, alive, id](ICoreWebView2*,
                            ICoreWebView2NavigationStartingEventArgs* args)
              -> HRESULT {
            if (alive.expired() || !IsCurrent(id)) {
              args->put_Cancel(TRUE);
            } else {
              OnNavigationStarting(args);
            }
            return S_OK;
          })
          .Get(),
      &token);
  webview->add_NavigationCompleted(
      Callback<ICoreWebView2NavigationCompletedEventHandler>(
          [this, alive, id](ICoreWebView2*,
                            ICoreWebView2NavigationCompletedEventArgs* args)
              -> HRESULT {
            if (!alive.expired() && IsCurrent(id)) {
              OnNavigationCompleted(args);
            }
            return S_OK;
          })
          .Get(),
      &token);
  // No new windows, no downloads.
  webview->add_NewWindowRequested(
      Callback<ICoreWebView2NewWindowRequestedEventHandler>(
          [](ICoreWebView2*, ICoreWebView2NewWindowRequestedEventArgs* args)
              -> HRESULT {
            args->put_Handled(TRUE);
            return S_OK;
          })
          .Get(),
      &token);
  ComPtr<ICoreWebView2_4> webview4;
  if (SUCCEEDED(webview.As(&webview4))) {
    webview4->add_DownloadStarting(
        Callback<ICoreWebView2DownloadStartingEventHandler>(
            [](ICoreWebView2*, ICoreWebView2DownloadStartingEventArgs* args)
                -> HRESULT {
              args->put_Cancel(TRUE);
              args->put_Handled(TRUE);
              return S_OK;
            })
            .Get(),
        &token);
  }
  job.webview = webview;
  return true;
}

void HtmlRenderer::ClearThenNavigate() {
  // The WebView is new, but the profile on disk is shared: clear cookies, storage and cache
  // first, and fail the job if that fails.
  const int64_t id = job_->id;
  std::weak_ptr<bool> alive = alive_;
  ComPtr<ICoreWebView2Profile2> profile2;
  HRESULT hr = job_->profile.As(&profile2);
  if (SUCCEEDED(hr)) {
    hr = profile2->ClearBrowsingDataAll(
        Callback<ICoreWebView2ClearBrowsingDataCompletedHandler>(
            [this, alive, id](HRESULT result) -> HRESULT {
              if (alive.expired() || !IsCurrent(id)) {
                return S_OK;
              }
              if (FAILED(result)) {
                LogHresult(L"clearing the WebView2 profile failed", result);
                Finish("clear", kNotRendered);
                return S_OK;
              }
              if (FAILED(job_->webview->Navigate(job_->navigate_to.c_str()))) {
                Finish("load", kNotLoaded);
              }
              return S_OK;
            })
            .Get());
  }
  if (FAILED(hr)) {
    LogHresult(L"clearing the WebView2 profile failed", hr);
    Finish("clear", kNotRendered);
  }
}

void HtmlRenderer::OnNavigationStarting(
    ICoreWebView2NavigationStartingEventArgs* args) {
  LPWSTR raw = nullptr;
  args->get_Uri(&raw);
  const std::wstring uri = raw ? raw : L"";
  if (raw != nullptr) {
    ::CoTaskMemFree(raw);
  }
  UINT64 navigation = 0;
  args->get_NavigationId(&navigation);
  BOOL redirected = FALSE;
  args->get_IsRedirected(&redirected);

  bool allow = false;
  if (!job_->printing) {
    if (!job_->navigation_started) {
      job_->navigation_started = true;  // the job's first navigation
      job_->navigation_id = navigation;
      allow = true;
    } else if (redirected && navigation == job_->navigation_id) {
      allow = true;  // the first navigation's own redirects
    }
    if (allow && html_rules::Block(uri, job_->blocked_ports, job_->page_prefix)) {
      allow = false;
    }
  }
  if (!allow) {
    Log(L"blocked a navigation to " + uri);
    args->put_Cancel(TRUE);
  }
}

void HtmlRenderer::OnNavigationCompleted(
    ICoreWebView2NavigationCompletedEventArgs* args) {
  UINT64 navigation = 0;
  args->get_NavigationId(&navigation);
  if (job_->printing || !job_->navigation_started ||
      navigation != job_->navigation_id) {
    return;
  }
  BOOL ok = FALSE;
  args->get_IsSuccess(&ok);
  int status = 200;
  ComPtr<ICoreWebView2NavigationCompletedEventArgs2> args2;
  if (SUCCEEDED(args->QueryInterface(IID_PPV_ARGS(&args2)))) {
    args2->get_HttpStatusCode(&status);
  }
  if (!ok || status >= 400) {
    COREWEBVIEW2_WEB_ERROR_STATUS web_error = COREWEBVIEW2_WEB_ERROR_STATUS_UNKNOWN;
    args->get_WebErrorStatus(&web_error);
    Log(L"job " + std::to_wstring(job_->id) + L" did not load: error " +
        std::to_wstring(static_cast<int>(web_error)) + L", HTTP " +
        std::to_wstring(status));
    Finish("load", kNotLoaded);
    return;
  }
  Print();
}

void HtmlRenderer::OnWebResourceRequested(
    int64_t id, ICoreWebView2WebResourceRequestedEventArgs* args) {
  ComPtr<ICoreWebView2WebResourceRequest> request;
  if (FAILED(args->get_Request(&request)) || !request) {
    return;
  }
  LPWSTR raw = nullptr;
  request->get_Uri(&raw);
  const std::wstring uri = raw ? raw : L"";
  if (raw != nullptr) {
    ::CoTaskMemFree(raw);
  }
  // A WebView whose job has ended loads nothing.
  const bool block =
      !IsCurrent(id) ||
      html_rules::Block(uri, job_->blocked_ports, job_->page_prefix);
  if (!block) {
    return;
  }
  Log(L"blocked a request to " + uri);
  ComPtr<ICoreWebView2WebResourceResponse> response;
  if (environment_ &&
      SUCCEEDED(environment_->CreateWebResourceResponse(
          nullptr, 403, L"Forbidden", L"", &response))) {
    args->put_Response(response.Get());
  }
}

void HtmlRenderer::Print() {
  ComPtr<ICoreWebView2_7> webview7;
  ComPtr<ICoreWebView2Environment6> env6;
  ComPtr<ICoreWebView2PrintSettings> settings;
  if (FAILED(job_->webview.As(&webview7)) || FAILED(environment_.As(&env6)) ||
      FAILED(env6->CreatePrintSettings(&settings))) {
    Finish("print", kNotRendered);
    return;
  }
  settings->put_Orientation(job_->landscape
                                ? COREWEBVIEW2_PRINT_ORIENTATION_LANDSCAPE
                                : COREWEBVIEW2_PRINT_ORIENTATION_PORTRAIT);
  settings->put_PageWidth(job_->width_in);
  settings->put_PageHeight(job_->height_in);
  settings->put_MarginTop(job_->margin_in);
  settings->put_MarginBottom(job_->margin_in);
  settings->put_MarginLeft(job_->margin_in);
  settings->put_MarginRight(job_->margin_in);
  settings->put_ShouldPrintBackgrounds(TRUE);
  settings->put_ShouldPrintHeaderAndFooter(FALSE);

  job_->printing = true;
  const int64_t id = job_->id;
  std::weak_ptr<bool> alive = alive_;
  const HRESULT hr = webview7->PrintToPdf(
      job_->pdf_path.c_str(), settings.Get(),
      Callback<ICoreWebView2PrintToPdfCompletedHandler>(
          [this, alive, id](HRESULT result, BOOL ok) -> HRESULT {
            if (alive.expired() || !IsCurrent(id)) {
              return S_OK;
            }
            if (FAILED(result) || !ok) {
              LogHresult(L"printing to PDF failed", result);
              Finish("print", kNotRendered);
            } else {
              Finish(nullptr, nullptr);
            }
            return S_OK;
          })
          .Get());
  if (FAILED(hr)) {
    LogHresult(L"printing to PDF failed", hr);
    Finish("print", kNotRendered);
  }
}

void HtmlRenderer::Finish(const char* code, const char* message) {
  if (!job_) {
    return;
  }
  std::unique_ptr<Job> job = std::move(job_);
  if (window_ != nullptr) {
    ::KillTimer(window_, kTimeoutTimer);
  }
  // The job's WebView goes with it; the next job gets a new one. It is closed from the message
  // loop, not from inside one of its own event handlers; until then its handlers see that the
  // job is over and refuse everything.
  if (job->controller) {
    finished_controllers_.push_back(job->controller);
    if (window_ != nullptr) {
      ::PostMessageW(window_, kCloseControllers, 0, 0);
    }
  }
  if (!job->page_dir.empty()) {
    std::error_code ec;
    std::filesystem::remove_all(job->page_dir, ec);
  }
  if (code == nullptr) {
    job->result->Success();
  } else {
    job->result->Error(code, message);
  }
}

void HtmlRenderer::CloseFinishedControllers() {
  std::vector<Microsoft::WRL::ComPtr<ICoreWebView2Controller>> done;
  done.swap(finished_controllers_);
  for (auto& c : done) {
    c->Close();
  }
}
