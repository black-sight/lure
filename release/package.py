#!/usr/bin/env python3
"""Build and verify local Go release candidates from an explicit source inventory."""
import argparse
import gzip
import hashlib
import io
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import tempfile


def run(args, cwd, env=None):
    subprocess.run(args, cwd=cwd, env=env, check=True)


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def archive(directory, output, prefix):
    # Normalize archive metadata; never include links, environment files or Git state.
    with output.open("xb") as file, gzip.GzipFile(filename="", mode="wb", fileobj=file, mtime=0) as zipped:
        with tarfile.open(mode="w", fileobj=zipped, format=tarfile.PAX_FORMAT) as tar:
            for path in sorted(directory.rglob("*")):
                if path.is_symlink():
                    raise ValueError("symlink in release contents")
                if not path.is_file():
                    continue
                data = path.read_bytes()
                info = tarfile.TarInfo(prefix + "/" + str(path.relative_to(directory)))
                info.size = len(data)
                info.mode = 0o755 if path.name == "lure" else 0o644
                info.mtime = 0
                tar.addfile(info, io.BytesIO(data))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--version", required=True)
    parser.add_argument("--output", default="dist")
    args = parser.parse_args()
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+(?:-[a-zA-Z0-9.]+)?", args.version):
        parser.error("use a version such as 1.0.0-local.1")
    root = Path(__file__).resolve().parent.parent
    output = Path(args.output).resolve()
    output.mkdir(parents=True, exist_ok=True)
    target = json.loads(subprocess.check_output(["go", "env", "-json", "GOOS", "GOARCH", "GOVERSION"], cwd=root))
    go = str(Path(subprocess.check_output(["go", "env", "GOROOT"], cwd=root, text=True).strip()) / "bin/go")
    if (target["GOOS"], target["GOARCH"]) != ("linux", "amd64"):
        parser.error("only the native Linux amd64 candidate is currently validated")
    label = "lure-" + args.version
    names = [label + "-source.tar.gz", label + "-linux-amd64.tar.gz", label + "-manifest.json", label + "-SHA256SUMS"]
    context = output / (label + "-container")
    if context.exists() or any((output / name).exists() for name in names):
        parser.error("candidate already exists; choose a new version/output directory")
    entries = [line for line in (root / "release/source-files.txt").read_text().splitlines() if line and not line.startswith("#")]
    if len(entries) != len(set(entries)):
        raise ValueError("duplicate source inventory entry")
    with tempfile.TemporaryDirectory(prefix="lure-package-", dir=output) as scratch:
        temp = Path(scratch)
        source = temp / "source"
        source.mkdir()
        for name in entries:
            relative = Path(name)
            if relative.is_absolute() or ".." in relative.parts:
                raise ValueError("invalid source inventory path")
            path = root / relative
            if path.is_symlink() or not path.is_file() or not path.resolve().is_relative_to(root):
                raise ValueError("missing or unsafe source inventory entry: " + name)
            dest = source / relative
            dest.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(path, dest)
        # All actual Go source and embedded assets must be explicitly reviewed.
        required = {str(p.relative_to(root)) for d in ("cmd", "internal") for p in (root / d).rglob("*") if p.is_file()}
        if not required.issubset(set(entries)):
            raise ValueError("unreviewed application files absent from source inventory")
        run(["make", "check", "GO=" + go], source)
        binary = temp / "binary"
        binary.mkdir()
        env = dict(os.environ, CGO_ENABLED="0")
        run([go, "build", "-trimpath", "-buildvcs=false", "-ldflags", "-X main.version=" + args.version, "-o", str(binary / "lure"), "./cmd/lure"], source, env)
        metadata = subprocess.check_output([go, "version", "-m", str(binary / "lure")], text=True)
        if "CGO_ENABLED=0" not in metadata or "sqlite" in metadata.lower():
            raise ValueError("candidate does not match generator build boundary")
        version = subprocess.check_output([str(binary / "lure"), "version"], text=True).strip()
        if version != args.version:
            raise ValueError("candidate version mismatch")
        config = temp / "private-config"
        run([str(binary / "lure"), "--data-dir", str(config), "init"], temp)
        if {p.name for p in config.iterdir()} != {"admin.token"}:
            raise ValueError("candidate created unexpected state")
        image = temp / "check.svg"
        run([str(binary / "lure"), "qr", "--url", "https://example.invalid/packaging", "--format", "svg", "--output", str(image)], temp)
        for name in ("README.md", "LICENSE"):
            shutil.copyfile(source / name, binary / name)
        shutil.copytree(source / "docs", binary / "docs")
        shutil.copytree(source / "licenses", binary / "licenses")
        (binary / "BUILD.txt").write_text(metadata)
        # Build the source tarball before packaging generated files or credentials.
        archive(source, output / names[0], label + "-source")
        archive(binary, output / names[1], label + "-linux-amd64")
        manifest = {"version": args.version, "target": "linux-amd64", "go": target["GOVERSION"], "cgo": False,
                    "source": [{"path": name, "sha256": digest(source / name)} for name in sorted(entries)],
                    "artifacts": [{"file": name, "sha256": digest(output / name)} for name in names[:2]],
                    "checks": ["isolated source make check", "native static build", "version", "credential-only init", "SVG CLI"]}
        (output / names[2]).write_text(json.dumps(manifest, indent=2) + "\n")
        (output / names[3]).write_text("".join(digest(output / name) + "  " + name + "\n" for name in names[:3]))
        context.mkdir()
        shutil.copyfile(binary / "lure", context / "lure")
        os.chmod(context / "lure", 0o755)
        shutil.copyfile(source / "release/Containerfile", context / "Containerfile")
        shutil.copyfile(binary / "LICENSE", context / "LICENSE")
        shutil.copytree(binary / "licenses", context / "licenses")
    print("Local candidate ready:", output / names[2])
    print("Nothing was committed, published or pushed.")


if __name__ == "__main__":
    main()
