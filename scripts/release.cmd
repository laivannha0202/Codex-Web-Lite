@echo off
setlocal
cd /d "%~dp0.."
if not defined GOEXE set "GOEXE=go"
"%GOEXE%" run ./scripts/release
exit /b %errorlevel%
