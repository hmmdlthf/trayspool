#ifndef RUNNER_FLUTTER_WINDOW_H_
#define RUNNER_FLUTTER_WINDOW_H_

#include <flutter/dart_project.h>
#include <flutter/encodable_value.h>
#include <flutter/flutter_view_controller.h>
#include <flutter/method_channel.h>
#include <windows.h>

#include <memory>

#include "html_renderer.h"
#include "win32_window.h"

// WM_COPYDATA from a second launch: dwData kInstanceCopyDataId, data "show" (no NUL).
constexpr ULONG_PTR kInstanceCopyDataId = 0x54535031;  // "TSP1"
constexpr char kInstanceShow[] = "show";

// A window that does nothing but host a Flutter view.
class FlutterWindow : public Win32Window {
 public:
  // Creates a new FlutterWindow hosting a Flutter view running |project|. The window shows
  // after the first frame unless |show_on_first_frame| is false.
  FlutterWindow(const flutter::DartProject& project, bool show_on_first_frame);
  virtual ~FlutterWindow();

 protected:
  // Win32Window:
  bool OnCreate() override;
  void OnDestroy() override;
  LRESULT MessageHandler(HWND window, UINT const message, WPARAM const wparam,
                         LPARAM const lparam) noexcept override;

 private:
  // The project to run.
  flutter::DartProject project_;

  bool show_on_first_frame_;

  // The Flutter instance hosted by this window.
  std::unique_ptr<flutter::FlutterViewController> flutter_controller_;

  // trayspool/instance: passes a second launch's "show" to Dart.
  std::unique_ptr<flutter::MethodChannel<flutter::EncodableValue>>
      instance_channel_;

  // trayspool/html: turns HTML jobs into PDFs.
  std::unique_ptr<HtmlRenderer> html_renderer_;
};

#endif  // RUNNER_FLUTTER_WINDOW_H_
