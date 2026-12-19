@echo off
rem One line, so cmd never reads this file again after the installer runs.
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0install.ps1" & pause
