# Windows CI runner

The `windows` job in `.github/workflows/ci.yml` runs on the owner's self-hosted Windows Server
2022 VM, labels `self-hosted` and `win-22-prox-vm`. It runs on pushes to `main` and tags, and on
pull requests from branches of this repository. Pull requests from forks never reach it: this
repository is public, and the VM runs whatever a workflow tells it to.

The job runs sections 1, 2 and 4 of [windows-checks.md](windows-checks.md): the test printers,
the Go tests on Windows, the release build, the Dart binding against the DLL (T7.3) and
`trayspool-smoke`. The checks that need a person still need one: the window, tray and prompts
(section 6), install, updates and uninstall (sections 5, 7 and 8), and the WebView2 probes (T11.9).

## One-time setup on the VM

1. **Register a runner for this repository.** On a personal GitHub account a runner serves one
   repository, so the gopos runner on this VM does not take TraySpool jobs. Add a second runner
   in its own folder:
   - GitHub, `hmmdlthf/trayspool`: Settings, Actions, Runners, New self-hosted runner, Windows
     x64. Follow its download steps in `C:\actions-runner-trayspool` (not the gopos runner's
     folder).
   - Configure it with these labels, as a service:
     ```powershell
     .\config.cmd --url https://github.com/hmmdlthf/trayspool --token <token from that page> `
       --name prox-vm-win-22-trayspool --labels win-22-prox-vm --runasservice
     ```
   - When it asks for the service's account, give a local administrator. The job then creates
     the test printers itself, and `flutter build windows` can make the symbolic links its
     plugins need. With the default `NT AUTHORITY\NETWORK SERVICE`, do step 3 by hand and turn on
     Developer Mode (step 2).
2. **Tools**, for all users (the service does not see per-user installs). Elevated, with
   Chocolatey (`https://chocolatey.org/install`):
   ```powershell
   choco install git visualstudio2022buildtools visualstudio2022-workload-vctools mingw -y
   ```
   - Git for Windows: checkout and Flutter use `git`.
   - Visual Studio Build Tools with the C++ workload is what `flutter build windows` compiles with.
   - `mingw` is gcc for cgo; check that `C:\ProgramData\mingw64\mingw64\bin` is on the system
     `PATH` (`gcc --version` and `objdump --version` answer in a new PowerShell).
   - The WebView2 Runtime: Windows Server 2022 does not have it, and the smoke test prints an
     html page. Install the Evergreen Bootstrapper from
     `https://developer.microsoft.com/microsoft-edge/webview2/`, elevated (it installs for the
     whole machine).
   - Only if the service account is not an administrator, turn on Developer Mode:
     `reg add HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\AppModelUnlock /t REG_DWORD /v AllowDevelopmentWithoutDevLicense /d 1 /f`
   - Go comes from `setup-go`. Flutter 3.50.3 is downloaded by the job once and kept in
     `C:\tools\flutter-3.50.3`; delete that folder to make the next run fetch it again.
   - Restart the runner service after installing, so it picks up the new `PATH`:
     `Restart-Service "actions.runner.*trayspool*"`.
3. **Test printers**, only if the service account is not an administrator. Elevated, from a
   checkout of this repository: section 1 of [windows-checks.md](windows-checks.md), items 1 and 2
   (leave the `Receipt` printer in place).
4. **Fork pull requests.** GitHub, `hmmdlthf/trayspool`: Settings, Actions, General, "Approval
   for running fork pull request workflows from contributors": choose "Require approval for all
   external contributors". The job's `if:` already keeps forks off the VM; this also stops their
   runs on GitHub's own runners until you approve them.

## If a run fails on the VM only

- "Waiting for a runner": the runner from step 1 is offline or missing the `win-22-prox-vm`
  label (Settings, Actions, Runners).
- "Building with plugins requires symlink support": step 1's administrator account or step 2's
  Developer Mode.
- The smoke test's html print fails: the WebView2 Runtime (step 2). If it is installed and still
  fails, WebView2 may not start under the service's account. Run the runner in a signed-in
  session instead: `config.cmd` without `--runasservice`, Windows signs that user in
  automatically, and `run.cmd` starts at sign-in.
