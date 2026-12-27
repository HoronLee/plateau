set minimum-version := "1.57.0"
set dotenv-load
set dotenv-override
set export
set unstable
set lists
set allow-duplicate-variables

export GOWORK := "off"

[windows]
set shell := ["powershell.exe", "-NoLogo", "-NoProfile", "-Command"]
