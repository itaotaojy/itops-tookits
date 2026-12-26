@echo off
setlocal
rem IT Ops Toolkit packaging entry (same as: pwsh -NoProfile -ExecutionPolicy Bypass -File package.ps1 %*)
rem Prefer PowerShell 7+ (pwsh) on PATH; otherwise use Windows PowerShell 5.1 via its absolute path
rem (package.ps1 is saved as UTF-8 with BOM so 5.1 reads the Chinese text correctly).
where pwsh >nul 2>nul
if %errorlevel%==0 goto use_pwsh

set "PSEXE=%SystemRoot%\System32\WindowsPowerShell\v1.0\powershell.exe"
if not exist "%PSEXE%" set "PSEXE=powershell"
"%PSEXE%" -NoProfile -ExecutionPolicy Bypass -File "%~dp0package.ps1" %*
set "RC=%errorlevel%"
goto done

:use_pwsh
pwsh -NoProfile -ExecutionPolicy Bypass -File "%~dp0package.ps1" %*
set "RC=%errorlevel%"

:done
if not "%RC%"=="0" pause
exit /b %RC%