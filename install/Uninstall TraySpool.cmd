@echo off
rem Run from %TEMP%, so this window does not keep the install folder in use.
cd /d "%TEMP%"
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0uninstall.ps1"
pause
