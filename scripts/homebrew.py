"""Render the macOS/Linux formula from GoReleaser's local build outputs."""
import json
from pathlib import Path
import re

dist = Path("dist")
version = json.loads((dist / "metadata.json").read_text())["version"]
if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+(?:-SNAPSHOT-[a-f0-9]+)?", version):
    raise SystemExit(f"Unexpected Homebrew version: {version!r}")

checksums = {}
for line in (dist / "checksums.txt").read_text().splitlines():
    digest, name = line.split(maxsplit=1)
    if name in checksums or not re.fullmatch(r"[0-9a-f]{64}", digest):
        raise SystemExit(f"Invalid checksum entry for {name}")
    checksums[name] = digest

repo = "https://github.com/noemaforge/rustydocs"
print(f'''class Rustydocs < Formula
  desc "Find stale documentation sections using Git history"
  homepage "{repo}"
  version "{version}"
  license "Apache-2.0"
''')
for os, platform in (("macos", "darwin"), ("linux", "linux")):
    print(f"  on_{os} do")
    for cpu, arch in (("arm", "arm64"), ("intel", "amd64")):
        filename = f"rustydocs_{version}_{platform}_{arch}.tar.gz"
        print(f'''    on_{cpu} do
      url "{repo}/releases/download/v{version}/{filename}"
      sha256 "{checksums[filename]}"
    end''')
    print("  end\n")

print('''  depends_on "git"

  def install
    bin.install "rustydocs"
  end

  test do
    assert_match "rustydocs v#{version}", shell_output("#{bin}/rustydocs --version")
  end
end''')
