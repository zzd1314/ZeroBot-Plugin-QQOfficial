@echo off
chcp 65001 >nul
title ZeroBot-Plugin QQOfficial (go run)
cd /d "%~dp0"
echo === ZeroBot-Plugin QQOfficial (run from source) ===
echo.

where go >nul 2>nul
if errorlevel 1 goto nogoo

echo [1/1] go run . (first start compiles, please wait)...
go run .
set "exitcode=%errorlevel%"
echo.
echo [exit] code=%exitcode%
pause
exit /b

:nogoo
echo [ERROR] Go not found in PATH. Please install Go first.
pause
exit /b 1
