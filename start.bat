@echo off
setlocal
pushd "%~dp0" || exit /b 1

where go.exe >nul 2>&1
if errorlevel 1 (
    echo Go 1.25 or later is required. Install Go and add it to PATH.
    popd
    pause
    exit /b 1
)

go run .
set "run_status=%errorlevel%"
popd

if not "%run_status%"=="0" pause
exit /b %run_status%
