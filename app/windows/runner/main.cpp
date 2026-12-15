#include <flutter/dart_project.h>
#include <flutter/flutter_view_controller.h>
#include <windows.h>

#include <algorithm>
#include <string>
#include <vector>

#include "flutter_window.h"
#include "utils.h"

namespace {

// One TraySpool per Windows session.
constexpr wchar_t kInstanceMutex[] = L"Local\\TraySpool.SingleInstance";
constexpr wchar_t kWindowClass[] = L"FLUTTER_RUNNER_WIN32_WINDOW";
constexpr wchar_t kWindowTitle[] = L"TraySpool";

bool HasArg(const std::vector<std::string>& args, const char* name) {
  return std::find(args.begin(), args.end(), name) != args.end();
}

// Takes the single-instance mutex. Returns false when another instance holds it. With
// |wait| (after an update, while the old version is closing), tries again every 250 ms for
// up to 45 s first: the old version may take 10 s or more to stop. |*mutex| is the held handle, or null if the mutex could not be made at
// all; then this instance runs without the check.
bool TakeInstanceMutex(bool wait, HANDLE* mutex) {
  const ULONGLONG deadline = ::GetTickCount64() + 45000;
  for (;;) {
    HANDLE m = ::CreateMutexW(nullptr, FALSE, kInstanceMutex);
    if (m == nullptr) {
      *mutex = nullptr;
      return true;
    }
    if (::GetLastError() != ERROR_ALREADY_EXISTS) {
      *mutex = m;
      return true;
    }
    ::CloseHandle(m);
    if (!wait || ::GetTickCount64() >= deadline) {
      return false;
    }
    ::Sleep(250);
  }
}

// Asks the running instance to show its window. Its window may still be starting, so look for
// it for up to 2 s.
void ShowRunningInstance() {
  HWND window = nullptr;
  for (int i = 0; i < 10 && window == nullptr; i++) {
    window = ::FindWindowW(kWindowClass, kWindowTitle);
    if (window == nullptr) {
      ::Sleep(200);
    }
  }
  if (window == nullptr) {
    return;
  }
  // This process was just started by the user, so it may hand the foreground on.
  DWORD pid = 0;
  ::GetWindowThreadProcessId(window, &pid);
  ::AllowSetForegroundWindow(pid);

  COPYDATASTRUCT data = {};
  data.dwData = kInstanceCopyDataId;
  data.cbData = static_cast<DWORD>(sizeof(kInstanceShow) - 1);
  data.lpData = const_cast<char*>(kInstanceShow);
  ::SendMessageTimeoutW(window, WM_COPYDATA, 0, reinterpret_cast<LPARAM>(&data),
                        SMTO_ABORTIFHUNG, 5000, nullptr);
}

}  // namespace

int APIENTRY wWinMain(_In_ HINSTANCE instance, _In_opt_ HINSTANCE prev,
                      _In_ wchar_t *command_line, _In_ int show_command) {
  std::vector<std::string> command_line_arguments =
      GetCommandLineArguments();
  const bool background = HasArg(command_line_arguments, "--background");
  const bool after_update = HasArg(command_line_arguments, "--after-update");

  HANDLE instance_mutex = nullptr;
  if (!TakeInstanceMutex(after_update, &instance_mutex)) {
    ShowRunningInstance();
    return EXIT_SUCCESS;
  }

  // Attach to console when present (e.g., 'flutter run') or create a
  // new console when running with a debugger.
  if (!::AttachConsole(ATTACH_PARENT_PROCESS) && ::IsDebuggerPresent()) {
    CreateAndAttachConsole();
  }

  // Initialize COM, so that it is available for use in the library and/or
  // plugins.
  ::CoInitializeEx(nullptr, COINIT_APARTMENTTHREADED);

  flutter::DartProject project(L"data");

  project.set_dart_entrypoint_arguments(std::move(command_line_arguments));

  // With --background the window stays hidden; Dart shows it from the tray.
  FlutterWindow window(project, /*show_on_first_frame=*/!background);
  Win32Window::Point origin(10, 10);
  Win32Window::Size size(900, 640);
  if (!window.Create(kWindowTitle, origin, size)) {
    return EXIT_FAILURE;
  }
  window.SetQuitOnClose(true);

  ::MSG msg;
  while (::GetMessage(&msg, nullptr, 0, 0)) {
    ::TranslateMessage(&msg);
    ::DispatchMessage(&msg);
  }

  ::CoUninitialize();
  if (instance_mutex != nullptr) {
    ::CloseHandle(instance_mutex);
  }
  return EXIT_SUCCESS;
}
