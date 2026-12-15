#ifndef RUNNER_HTML_RENDERER_H_
#define RUNNER_HTML_RENDERER_H_

#include <flutter/binary_messenger.h>
#include <flutter/encodable_value.h>
#include <flutter/method_channel.h>
#include <flutter/method_result.h>
#include <windows.h>
#include <wrl.h>

#include <WebView2.h>

#include <cstdint>
#include <memory>
#include <string>
#include <vector>

// Turns an HTML job into a PDF in a hidden WebView2, for the trayspool/html channel:
//   render {id, origin, html, url, pageWidthIn, pageHeightIn, marginIn, landscape, pdfPath,
//           timeoutMs, userDataDir, blockedPorts}  -> success, or an error whose message is a
//           plain sentence for the site
//   cancel {id}                                   -> stops that render; it ends with "cancelled"
//   runtimeMissing                                -> true when the WebView2 Runtime is missing
// One render at a time, all on the UI thread. The page never shows: it lives in a popup window
// that is never shown, with the WebView2 controller set invisible.
class HtmlRenderer {
 public:
  explicit HtmlRenderer(flutter::BinaryMessenger* messenger);
  ~HtmlRenderer();

  HtmlRenderer(const HtmlRenderer&) = delete;
  HtmlRenderer& operator=(const HtmlRenderer&) = delete;

 private:
  using Result = std::unique_ptr<flutter::MethodResult<flutter::EncodableValue>>;

  // The render in progress.
  struct Job {
    int64_t id = 0;
    std::wstring navigate_to;  // the job's page: its URL, or the markup's virtual-host URL
    std::wstring page_dir;     // the markup's folder, deleted afterwards; empty for a URL
    std::wstring page_prefix;  // "/<id>/": the part of the page host the job may load
    std::wstring pdf_path;
    double width_in = 0, height_in = 0, margin_in = 0;
    bool landscape = false;
    std::vector<int> blocked_ports;
    Result result;
    bool navigation_started = false;
    UINT64 navigation_id = 0;
    bool printing = false;
  };

  void HandleMethodCall(const flutter::MethodCall<flutter::EncodableValue>& call,
                        Result result);
  void Render(const flutter::EncodableMap& args, Result result);
  void Cancel(int64_t id);

  // Creates the hidden window once. Returns false when it can't be made.
  bool EnsureWindow();
  // Creates the environment and the controller on first use, then starts the job.
  void CreateWebView(const std::wstring& user_data_dir);
  void ConfigureWebView();
  // Clears the profile, then navigates to the job's page.
  void Start();
  void Navigate();
  void OnNavigationStarting(ICoreWebView2NavigationStartingEventArgs* args);
  void OnNavigationCompleted(ICoreWebView2NavigationCompletedEventArgs* args);
  void OnWebResourceRequested(ICoreWebView2WebResourceRequestedEventArgs* args);
  void Print();
  // Ends the job: success when |code| is null, else an error with |message|. Stops the page,
  // goes to about:blank and deletes the markup's folder.
  void Finish(const char* code, const char* message);
  // Whether |id| is still the job in progress (callbacks can outlive their job).
  bool IsCurrent(int64_t id) const;

  static LRESULT CALLBACK WindowProc(HWND window, UINT message, WPARAM wparam,
                                     LPARAM lparam);

  std::unique_ptr<flutter::MethodChannel<flutter::EncodableValue>> channel_;
  HWND window_ = nullptr;
  Microsoft::WRL::ComPtr<ICoreWebView2Environment> environment_;
  Microsoft::WRL::ComPtr<ICoreWebView2Controller> controller_;
  Microsoft::WRL::ComPtr<ICoreWebView2> webview_;
  Microsoft::WRL::ComPtr<ICoreWebView2Profile> profile_;
  std::wstring pages_dir_;
  bool creating_ = false;
  // Our own about:blank navigation after a job may start without a job.
  bool allow_blank_ = false;
  std::unique_ptr<Job> job_;
  // Callbacks from WebView2 hold a weak copy and do nothing once this is gone.
  std::shared_ptr<bool> alive_ = std::make_shared<bool>(true);
};

#endif  // RUNNER_HTML_RENDERER_H_
