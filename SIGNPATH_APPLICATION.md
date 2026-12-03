# SignPath Foundation — application draft (ready to send)

Apply at https://signpath.org (OSS application form) or by email to
oss-support@signpath.org with the details below. Replace `<your-github-username>`.

---

**Project name:** FastGrab

**Repository:** https://github.com/<your-github-username>/FastGrab

**Project website / download page:** https://github.com/<your-github-username>/FastGrab/releases

**License:** MIT (OSI-approved, no dual licensing)

**Description:**
FastGrab is a free, open-source video download manager for Windows with a
Bengali user interface, built in Go on top of the open-source yt-dlp engine
and ffmpeg. It downloads publicly accessible media that users have the right
to download and respects sites' terms of service; it does not bypass DRM or
paywalls. Features include quality selection (including MP3 audio), playlist
downloads, pause/resume, a Chrome/Edge companion extension, and an installer
with in-place update support. The app runs entirely locally, has no ads and
no telemetry.

**Artifacts to be signed:** `FastGrab.exe` and `FastGrab-Setup.exe`, both
built from this repository by GitHub Actions
(`.github/workflows/release.yml`) on GitHub-hosted runners.

**Third-party components:** The installer bundles the official, unmodified
upstream builds of yt-dlp (Unlicense) and ffmpeg (LGPL). These are included
in the signed installer but will not be signed with the project certificate.
All FastGrab source code and build scripts are maintained in this repository
under the MIT license.

**Release status:** The project is actively maintained and already released
(GitHub Releases) in the form to be signed.

**Code signing policy:** Published in the repository README ("Code signing
policy" section), including the attribution "Free code signing provided by
SignPath.io, certificate by SignPath Foundation". The maintainer acts as
author, reviewer and approver; contributions from non-committers are reviewed
before merging. MFA is enabled on the maintainer's GitHub and SignPath
accounts.

**Contact:** <your email>
