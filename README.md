# AI Image Marker

A free desktop utility for adding an AI-generation declaration to JPEG, PNG, TIFF and WebP images. Drop a batch into the queue, choose a declaration, then select **Label images**. By default the app saves a labelled copy beside each original. Select an image to see its saved AI marking under the preview filename. Images with an existing AI disclosure show a shield and **Already labelled** in either queue view. A supported AI source type in a C2PA creation action shows **Declared in Content Credentials** beneath the badge. These files are skipped during import. The shield identifies a recorded disclosure; signature validation is separate. After saving a labelled copy, the badge reads that copy. Choose **View metadata** to see the value actually stored in the file.
<img width="1275" height="815" alt="AI image marker" src="https://github.com/user-attachments/assets/7bc1bd90-a1a0-4ec1-9696-5af76391273f" />

The Windows, macOS and Linux apps share the same interface, queue, settings, reports and metadata engine. Wails displays the HTML interface using the platform web view. Processing runs locally in Go and ExifTool. The app requires no account.

## Download and run

On GitHub, open **Releases**, choose your platform and extract the archive.

| Download | Launch | Requirements |
| --- | --- | --- |
| windows-amd64 | AI Image Marker.exe | 64-bit Windows on Intel/AMD, Microsoft Edge WebView2 Runtime |
| darwin-arm64 | AI Image Marker.app | Apple silicon Mac with system Perl |
| darwin-amd64 | AI Image Marker.app | Intel Mac with system Perl |
| linux-amd64 | ai-image-marker | Ubuntu 24.04 or compatible desktop, GTK 3, WebKitGTK 4.1, Perl and xdg-utils. Keep the extracted folder together. |

Community builds have no Windows publisher signature or Apple notarization. The Mac bundle is ad-hoc signed. Managed devices may require approval from their administrator.

## What the app writes

The machine-readable declaration is **IPTC Digital Source Type**, stored in XMP. The default value is `http://cv.iptc.org/newscodes/digitalsourcetype/trainedAlgorithmicMedia`. Settings also support composite images and an optional readable description. The app skips existing source types, recognised AI declarations and detected Content Credentials. It checks metadata and image data before publishing an output. A declaration describes the origin you select.

Settings can enable updating originals with a backup. Auto-start is optional. Completed batch reports are stored locally and may contain full file paths. **Saved logs** opens their folder. **Export report** saves the current queue as CSV.

## Publish your own copy on GitHub

1. Extract the source ZIP. In GitHub Desktop, choose **File → Add local repository** and select the folder containing this README. If prompted, create a repository there. Ensure the first commit includes the source, the two ExifTool archives and the hidden `.github/workflows/build.yml` file.
2. Commit the files and choose **Publish repository**. Clear **Keep this code private** to publish it as open source.
3. In GitHub, open **Actions → Build desktop downloads**. A push to the main branch builds all four packages. You can also choose **Run workflow**. Download the workflow artifacts to try a build.
4. To give customers a permanent download page, push a version tag such as `v2.3.0`. Once all builds succeed, the workflow attaches the four downloads to that tag under **Releases**. If maintaining a fork, enable Actions in the fork first.

Standard GitHub-hosted runners are free for public repositories. See [GitHub Actions billing](https://docs.github.com/en/actions/concepts/billing-and-usage).

## Build locally

Install Go 1.26 and Python 3.9+ (used for packaging). On macOS install Xcode Command Line Tools. On Ubuntu 24.04 install `build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev`. The first build downloads pinned Go dependencies. The UI assets and ExifTool distributions are in this repository.

Run from the repository root:

    python3 scripts/build.py

On Windows use `py -3 scripts/build.py`. The resulting archive is in `dist/`. No Node.js installation or frontend compilation is needed. Each native build targets the current machine's OS and architecture. To build the Windows x64 archive from a Mac or Linux machine:

    GOOS=windows GOARCH=amd64 CGO_ENABLED=0 python3 scripts/build.py

## Development and testing

- `ui/index.html` contains the shared interface.
- `main.go` connects it to file dialogs, the queue, settings and reports.
- `internal/desktop` manages batch processing and thumbnails. `internal/marker` reads, writes and verifies metadata. `internal/presentation` formats results.
- `engine_*.go` locates the platform's bundled ExifTool. Windows includes its own Perl runtime. macOS and Linux use system Perl.
- `go test ./internal/...` runs the unit tests. For full integration tests, extract the bundled ExifTool source and set `AI_MARKER_TEST_EXIFTOOL` to the absolute path to its exiftool script and `AI_MARKER_TEST_REFERENCE` to its t/images folder. Optionally set `AI_MARKER_TEST_SIGNED` to a real C2PA-signed JPEG fixture. Then run `go test -race ./internal/...` on macOS or Linux.

Before publishing a customer release, try a clean image and an already-labelled image on each target desktop. Check drag-and-drop, metadata inspection, CSV export and reopening the app.

## License

AI Image Marker is MIT licensed. Bundled components retain their own licenses. See LICENSE and THIRD-PARTY-NOTICES.txt.

The Windows manifest and icon are in `assets/`. A prebuilt Go resource object is included for ordinary builds. To regenerate it after editing either asset:

    go run github.com/akavel/rsrc@v0.10.2 -arch amd64 -manifest assets/app.manifest -ico assets/app.ico -o rsrc_windows_amd64.syso
