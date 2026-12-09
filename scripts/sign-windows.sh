#!/bin/sh
# Signs a Windows executable with Azure Trusted Signing. MyGo calls this for
# every file it produces (the app, its helpers, the installer and uninstaller)
# when windows.signCommand is set; %1 is the path to sign.
#
# The command is taken from AZURE_SIGN_COMMAND, a full command in which the
# literal %1 is replaced with the file. A ready Azure Trusted Signing command
# looks like this (install AzureSignTool first: dotnet tool install --global
# AzureSignTool):
#
#   AzureSignTool sign -kvu https://<vault>.vault.azure.net/ \
#     -kvi <client-id> -kvt <tenant-id> -kvs <client-secret> \
#     -kvc <certificate-name> -fd sha256 \
#     -tr http://timestamp.acs.microsoft.com -td sha256 -v %1
#
# When AZURE_SIGN_COMMAND is empty the script exits successfully without
# signing, so local and unconfigured CI builds still work (they are ad-hoc
# signed by MyGo). That keeps this script safe to leave in mygo.json.
set -eu

file="${1:-}"
[ -n "$file" ] || exit 0
[ -n "${AZURE_SIGN_COMMAND:-}" ] || exit 0

# Expand %1 safely: the command is split on spaces, which is enough for the
# paths and URLs a signing command carries. The file is appended as the last
# argument so no quoting gymnastics are needed for its own spaces.
cmd=$(printf '%s\n' "$AZURE_SIGN_COMMAND" | sed 's/%1//g')
# shellcheck disable=SC2086
$cmd "$file"
