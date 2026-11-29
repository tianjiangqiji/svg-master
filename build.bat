@echo off
rem ============================================================
rem  SVG Master - one-click portable build
rem  Output: dist\svg-master\  (svg-master.exe + data\ + docs)
rem
rem  Pipeline:
rem    [2] tools\winres : icon.svg -> icon.ico -> rsrc_windows_amd64.syso
rem    [4] go build     : links that .syso, so the exe carries the icon
rem
rem  NOTE: keep this file pure ASCII. cmd.exe parses .bat with the
rem  OEM codepage, so UTF-8 Chinese text here would corrupt parsing.
rem ============================================================
setlocal
rem Go tools print UTF-8; without this cmd renders it as mojibake.
chcp 65001 >nul
cd /d "%~dp0"

set APPNAME=svg-master
set OUTDIR=dist\%APPNAME%
set LDFLAGS=-s -w -H windowsgui
set CGO_ENABLED=0
set GOFLAGS=-mod=mod

echo.
echo [1/6] Preparing output folder ...
rem NOTE: keep this block ASCII - delete only exe and docs, KEEP data\
if exist "%OUTDIR%\%APPNAME%.exe" (
    rem Antivirus and Explorer preview can hold a freshly built exe for a
    rem moment, so retry a few times before declaring it really locked.
    call :rm_exe
    if errorlevel 1 exit /b 1
)
if exist "%OUTDIR%\%APPNAME%.exe~" del /q "%OUTDIR%\%APPNAME%.exe~" 2>nul
if exist "%OUTDIR%\README.md" del /q "%OUTDIR%\README.md" 2>nul
if exist "%OUTDIR%\README-FIRST.txt" del /q "%OUTDIR%\README-FIRST.txt" 2>nul
if not exist "%OUTDIR%" mkdir "%OUTDIR%" 2>nul
if not exist "%OUTDIR%\data" mkdir "%OUTDIR%\data" 2>nul
if errorlevel 1 goto :fail

echo [2/6] Building icon resource ...
rem Idempotent: re-renders only when assets\icon.svg is newer than the ico.
go run ./tools/winres
if errorlevel 1 goto :fail

echo [3/6] Resolving modules ...
go mod tidy
if errorlevel 1 echo   [warn] go mod tidy failed, continuing

echo [4/6] Building %APPNAME%.exe ...
go build -trimpath -ldflags "%LDFLAGS%" -o "%OUTDIR%\%APPNAME%.exe" .
if errorlevel 1 goto :fail

echo [5/6] Copying extra files ...
if exist "README.md" copy /y "README.md" "%OUTDIR%\README.md" >nul 2>&1
if exist "README-FIRST.txt" copy /y "README-FIRST.txt" "%OUTDIR%\README-FIRST.txt" >nul 2>&1

echo [6/6] Verifying ...
if not exist "%OUTDIR%\%APPNAME%.exe" goto :fail
for %%F in ("%OUTDIR%\%APPNAME%.exe") do set SIZE=%%~zF
rem Read the PE resource table back: a missing icon still links fine,
rem so "the exe exists" says nothing about whether the logo made it in.
go run ./tools/winres -verify "%OUTDIR%\%APPNAME%.exe"
if errorlevel 1 goto :fail

echo.
echo ============================================================
echo  Build finished
echo  Folder: %OUTDIR%
echo  exe   : %APPNAME%.exe  (%SIZE% bytes)
echo ============================================================
dir /b "%OUTDIR%"
echo.
exit /b 0

:rm_exe
rem Delete the old exe, tolerating a short-lived lock. exit /b 1 if stuck.
set RM_RETRY=0
:rm_exe_loop
del /q "%OUTDIR%\%APPNAME%.exe" 2>nul
if not exist "%OUTDIR%\%APPNAME%.exe" exit /b 0
set /a RM_RETRY+=1
if %RM_RETRY% GEQ 6 goto :rm_exe_locked
ping -n 2 127.0.0.1 >nul 2>&1
goto :rm_exe_loop

:rm_exe_locked
echo   [ERROR] cannot remove %OUTDIR%\%APPNAME%.exe
echo           close the running %APPNAME%.exe first, then retry.
exit /b 1

:fail
echo.
echo [ERROR] Build failed.
exit /b 1
