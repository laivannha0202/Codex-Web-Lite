@echo off
rem One release build: bin\cwl.exe. Keep it boring: `-trimpath` and stripped
rem symbols, no self-referential hash (integration.SelfHash is the identity
rem `cwl install --check` actually compares).
setlocal
cd /d "%~dp0.."

set GOEXE=D:\tools\go\bin\go.exe
if exist "%GOEXE%" goto found
for /f "delims=" %%G in ('where go 2^>nul') do (
  set GOEXE=%%G
  goto found
)
echo go.exe not found: install Go or set GOEXE
exit /b 1
:found

"%GOEXE%" build -trimpath -ldflags "-s -w" -o bin\cwl.exe ./cmd/cwl
if errorlevel 1 exit /b 1

for /f "skip=1 tokens=* delims=" %%H in ('certutil -hashfile bin\cwl.exe SHA256') do (
  set FINAL=%%H
  goto done
)
:done
set FINAL=%FINAL: =%
echo bin\cwl.exe sha256 %FINAL%
