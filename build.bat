@echo off
rem Builds exifstrip.exe for this Windows PC. Requires Go 1.21+ (https://go.dev/dl/)
setlocal
set CGO_ENABLED=0
go test ./... || goto :fail
go build -trimpath -ldflags "-s -w" -o exifstrip.exe . || goto :fail
echo.
echo Built exifstrip.exe
goto :eof
:fail
echo Build failed.
exit /b 1
