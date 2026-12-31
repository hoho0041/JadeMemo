@echo off
setlocal
pushd "%~dp0" || exit /b 1

where go.exe >nul 2>&1
if errorlevel 1 (
    echo Go 1.25 or later is required. Install Go and add it to PATH.
    popd
    exit /b 1
)

if not exist "dist\" (
    mkdir "dist" || (
        popd
        exit /b 1
    )
)

go -C src build -o "../dist/qingjian.exe" .
set "build_status=%errorlevel%"
popd
exit /b %build_status%
