@echo off
rem One line: the uninstaller deletes this file, and cmd reads a batch file line by line.
rem It runs from %TEMP%, so this window does not keep the install folder in use.
cd /d "%TEMP%" & powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0uninstall.ps1" & pause
