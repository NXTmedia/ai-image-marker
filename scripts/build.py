"""Build a desktop download for the native host. Set GOOS/GOARCH for Windows cross-builds."""
import json
import os
from pathlib import Path
import plistlib
import shutil
import subprocess
import tarfile
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
os.chdir(ROOT)
env = json.loads(subprocess.check_output(["go", "env", "-json", "GOOS", "GOARCH"]))
system, arch = env["GOOS"], env["GOARCH"]
if system not in ("windows", "darwin", "linux") or (system == "windows" and arch != "amd64"):
    raise SystemExit("Build on macOS, Linux or 64-bit x86 Windows.")
dist = ROOT / "dist"
dist.mkdir(exist_ok=True)
name = "AI-Image-Marker-" + system + "-" + arch
with tempfile.TemporaryDirectory() as temp:
    staging = Path(temp) / "AI Image Marker"
    resources = staging
    binary = staging / ("AI Image Marker.exe" if system == "windows" else "ai-image-marker")
    if system == "darwin":
        contents = staging / "AI Image Marker.app" / "Contents"
        resources = contents / "Resources"
        binary = contents / "MacOS" / "ai-image-marker"
        contents.mkdir(parents=True)
        (contents / "Info.plist").write_bytes(plistlib.dumps({
            "CFBundleExecutable": binary.name, "CFBundleName": "AI Image Marker",
            "CFBundleIdentifier": "org.aiimagemarker.desktop", "CFBundlePackageType": "APPL",
            "CFBundleVersion": "2.3.0", "CFBundleShortVersionString": "2.3.0",
            "NSHighResolutionCapable": True,
        }))
    resources.mkdir(parents=True, exist_ok=True)
    binary.parent.mkdir(parents=True, exist_ok=True)
    tags = "production,webkit2_41" if system == "linux" else "production"
    flags = "-s -w -H=windowsgui" if system == "windows" else "-s -w"
    subprocess.run(["go", "build", "-trimpath", "-tags", tags, "-ldflags", flags,
                    "-o", str(binary), "."], check=True)
    if system != "windows":
        tool = resources / "exiftool"
        with tarfile.open("third_party/ExifTool-13.63-source.tar.gz") as archive:
            for member in archive:
                rel = Path(member.name).relative_to("exiftool-13.63")
                if member.isfile() and (rel == Path("exiftool") or rel.parts[:1] == ("lib",)):
                    target = tool / rel
                    target.parent.mkdir(parents=True, exist_ok=True)
                    target.write_bytes(archive.extractfile(member).read())
    for file in ["LICENSE", "THIRD-PARTY-NOTICES.txt"]:
        shutil.copy(file, resources)
    shutil.copytree("third_party", resources / "third_party",
                    ignore=shutil.ignore_patterns("*source.tar.gz"))
    if system == "darwin":
        subprocess.run(["codesign", "--force", "--sign", "-", str(contents.parent)], check=True)
    if system == "linux":
        package = dist / (name + ".tar.gz")
        with tarfile.open(package, "w:gz") as out:
            out.add(staging, arcname=staging.name)
    else:
        package = dist / (name + ".zip")
        with zipfile.ZipFile(package, "w", zipfile.ZIP_DEFLATED) as out:
            for file in sorted(staging.rglob("*")):
                if file.is_file():
                    out.write(file, file.relative_to(staging.parent))
    print(package)
