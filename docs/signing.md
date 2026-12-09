# Code signing and notarization

Release builds are signed when the repository secrets below are present.
Without them, macOS builds fall back to ad-hoc signing and Windows builds are
unsigned. A fork with no secrets still releases usable installers; only the
trust prompts differ. The whole flow is in `.github/workflows/release.yml`.

## macOS — Developer ID and notarization

Export the **Developer ID Application** certificate (with its private key)
from Keychain Access as a `.p12` with a password, then add these secrets:

| Secret | Value |
| --- | --- |
| `MACOS_CERTIFICATE` | `base64 -i certificate.p12` |
| `MACOS_CERTIFICATE_PASSWORD` | the `.p12` password |
| `APPLE_ID` | the Apple ID of the developer account |
| `APPLE_TEAM_ID` | the team ID in the certificate name, e.g. `ABCDE12345` |
| `APPLE_APP_PASSWORD` | an app-specific password from account.apple.com |

The macOS job imports the certificate into a temporary keychain, stores the
notary credentials with `xcrun notarytool store-credentials`, and passes the
identity to `mygo build -sign`. MyGo signs the app and the disk image with the
hardened runtime, submits the image to Apple, waits for it, and staples the
ticket. Without `MACOS_CERTIFICATE` the job keeps the old ad-hoc build.

An App Store Connect API key can replace the Apple ID password: give
`notarytool store-credentials` the key file, ID and issuer with `--key`,
`--key-id` and `--issuer` instead.

## Windows — Azure Trusted Signing

Azure Trusted Signing keeps the private key in the cloud, so no certificate
file is checked in. Add these secrets:

| Secret | Value |
| --- | --- |
| `AZURE_KEY_VAULT_URL` | e.g. `https://my-vault.vault.azure.net/` |
| `AZURE_CLIENT_ID` | the app registration's client ID |
| `AZURE_TENANT_ID` | the Azure tenant ID |
| `AZURE_CLIENT_SECRET` | the app registration's client secret |
| `AZURE_CERTIFICATE_NAME` | the certificate name in the signing account |

The Windows job installs the `AzureSignTool` dotnet tool and sets
`AZURE_SIGN_COMMAND`. `mygo.json` sets `windows.signCommand` to
`scripts/sign-windows.sh`, which MyGo calls for every executable it produces —
the app, the installer, the uninstaller, and the copies inside the update
archive — so all of them are signed. Without `AZURE_CLIENT_ID` the script
exits without signing and the Windows build is left unsigned.

The command template uses `%1` for the file. To use a different signing
provider, set `AZURE_SIGN_COMMAND` to any command containing `%1`.

## Local builds

`scripts/build.sh` uses the first `Apple Development` identity it finds, so a
developer's own builds keep their macOS permission grants across rebuilds;
set `MACOS_SIGNING_IDENTITY` to override it. It never notarizes — that is for
release images only. Windows local builds are unsigned unless
`AZURE_SIGN_COMMAND` is set in the environment.

## Verifying a release

- **macOS**: `codesign -dv --verbose=4 OmniFlow.app` shows the `Developer ID`
  authority; `xcrun stapler validate OmniFlow.dmg` confirms the notarization
  ticket.
- **Windows**: right-click the `.exe` → Properties → Digital Signatures, and
  check the signer and the timestamp.
- **Both**: download `checksums.txt` from the release and verify with
  `sha256sum -c checksums.txt` (or `certutil -hashfile` on Windows).
