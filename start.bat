@echo off
setlocal
pushd "%~dp0" || exit /b 1

if not exist "dist\qingjian.exe" (
    call ".\build.bat"
    if errorlevel 1 (
        popd
        pause
        exit /b 1
    )
)

".\dist\qingjian.exe"
set "run_status=%errorlevel%"
popd

if not "%run_status%"=="0" pause
exit /b %run_status%
