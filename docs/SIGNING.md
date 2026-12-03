# Windows code signing with SignPath Foundation (free for OSS)

FastGrab's Windows binaries are signed through
[SignPath.io](https://signpath.io) with a certificate issued by the
[SignPath Foundation](https://signpath.org), which provides free code
signing for qualifying open-source projects. Signed builds no longer trigger
the Windows SmartScreen "unrecognized app" warning.

Free code signing provided by SignPath.io, certificate by SignPath Foundation.

## How it works

1. `.github/workflows/release.yml` builds `FastGrab.exe` on a GitHub-hosted
   runner and uploads it as a workflow artifact.
2. The artifact is submitted to SignPath
   (`signpath/github-action-submit-signing-request`). SignPath verifies via
   its GitHub App that the artifact really came from this repository's
   workflow, then signs it after maintainer approval.
3. The installer is rebuilt around the signed `FastGrab.exe` and submitted
   for signing the same way.
4. The signed `FastGrab-Setup.exe` is published as a GitHub Release.

Bundled third-party binaries (`yt-dlp.exe`, `ffmpeg.exe`) are official
upstream builds; they ship inside the signed installer but are not signed
with the project certificate.

## One-time setup (maintainer)

### 1. Repository prerequisites

- Public GitHub repository with an OSI-approved license (this repo: MIT) ✔
- Automated builds on GitHub-hosted runners ✔ (`.github/workflows/`)
- At least one published release in the form to be signed ✔
- MFA enabled on the GitHub and SignPath accounts of all team members
- Code signing policy published in the README ✔

### 2. Apply to the SignPath Foundation

Apply at <https://signpath.org> (OSS application) with the repository URL.
Approval usually takes a few days. A ready-to-send application draft is in
`SIGNPATH_APPLICATION.md`.

### 3. Configure SignPath.io

After approval, in the SignPath.io console:

1. Add the **GitHub.com** trusted build system to the organization and link
   it to the project; install the **SignPath GitHub App** on this repository.
2. Create a project with slug **`fastgrab`**.
3. Create a signing policy with slug **`release-signing`** (manual approval
   by the maintainer for each signing request).
4. Create two artifact configurations:
   - **`fastgrab-exe`** — root element *zip-file* containing a *pe-file*
     `FastGrab.exe`, signing method *Authenticode*.
   - **`fastgrab-setup`** — root element *zip-file* containing a *pe-file*
     `FastGrab-Setup.exe`, signing method *Authenticode*.
5. Create an API token for a user with *submitter* permission on the project
   and policy.

### 4. Configure GitHub

Repository → Settings → Secrets and variables → Actions:

| Name | Kind | Value |
| --- | --- | --- |
| `SIGNPATH_API_TOKEN` | secret | API token from step 3.5 |
| `SIGNPATH_ORGANIZATION_ID` | variable | Organization ID shown in SignPath.io |

### 5. Release

Push a tag (`git tag v2.1.1 && git push origin v2.1.1`). The release
workflow builds, submits both signing requests (approve them in SignPath.io
when prompted), and publishes the signed installer as a GitHub Release.
