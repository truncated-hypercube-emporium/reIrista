#!/usr/bin/env python3
"""Build release archives for every supported machine into dist/release/<version>/.

usage: python3 tools/build_release.py [--version 1.0.0] [--only linux-amd64,...]

Pure Go, so everything cross-compiles from any machine with Go. Archives are
reproducible: same commit, Go version and --version give the same bytes. AGPL-3.0.
"""
import argparse, gzip, hashlib, io, os, pathlib, subprocess, sys, tarfile, zipfile, time

ROOT = pathlib.Path(__file__).resolve().parent.parent
TARGETS = {  # name -> GOOS, GOARCH, extra env
    "linux-amd64": ("linux", "amd64", {}),
    "linux-arm64": ("linux", "arm64", {}),          # Raspberry Pi 3/4/5 (64-bit), most NAS
    "linux-armv6": ("linux", "arm", {"GOARM": "6"}),  # every 32-bit Raspberry Pi
    "linux-386": ("linux", "386", {}),
    "windows-amd64": ("windows", "amd64", {}),
    "macos-arm64": ("darwin", "arm64", {}),
    "macos-amd64": ("darwin", "amd64", {}),
}


def out(*cmd, **kw):
    return subprocess.run(cmd, cwd=ROOT, check=True, capture_output=True, text=True, **kw).stdout.strip()


def third_party(env):
    """Licenses of everything compiled in (the BSD/MIT ones must travel with binaries)."""
    goroot = pathlib.Path(out("go", "env", "GOROOT"))
    parts = [("The Go standard library", next(p for p in (goroot / "LICENSE", goroot.parent / "LICENSE",
              pathlib.Path("/usr/share/doc/golang-go/copyright")) if p.exists()))]
    mods = out("go", "list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{end}}{{end}}",
               "./cmd/reirista", env=env)
    for line in sorted(set(l for l in mods.splitlines() if l)):
        path, ver, d = line.split("\t")
        found = sorted(p for p in pathlib.Path(d).iterdir()
                       if p.is_file() and p.name.upper().startswith(("LICENSE", "COPYING", "NOTICE", "PATENTS")))
        if not found:
            sys.exit("no license file found for " + path)
        parts += [("%s %s (%s)" % (path, ver, p.name), p) for p in found]
    parts.append(("Montserrat fonts", ROOT / "web/static/fonts/OFL.txt"))
    return "\n".join("%s\n%s\n\n%s\n" % (t, "=" * len(t), p.read_text(encoding="utf-8", errors="replace")) for t, p in parts)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--version", default="")
    ap.add_argument("--only", default="")
    a = ap.parse_args()
    if (ROOT / "web/static/fonts/Montserrat-Regular.woff").read_bytes()[:40].find(b"git-lfs") >= 0:
        sys.exit("web/static/fonts are Git LFS pointers: run 'git lfs pull' first")
    version = a.version or out("git", "describe", "--tags", "--always", "--dirty")
    when = int(out("git", "log", "-1", "--format=%ct"))
    dest = ROOT / "dist/release" / version
    dest.mkdir(parents=True, exist_ok=True)
    names = a.only.split(",") if a.only else list(TARGETS)
    sums = []
    for name in names:
        goos, arch, extra = TARGETS[name]
        env = dict(os.environ, CGO_ENABLED="0", GOOS=goos, GOARCH=arch, **extra)
        exe = "reirista.exe" if goos == "windows" else "reirista"
        tmp = dest / ("." + name)
        out("go", "build", "-trimpath", "-buildvcs=false", "-ldflags", "-s -w -buildid= -X main.version=" + version,
            "-o", str(tmp), "./cmd/reirista", env=env)
        files = {exe: (tmp.read_bytes(), 0o755)}
        tmp.unlink()

        def add(src, as_name=None, mode=0o644):
            files[as_name or pathlib.Path(src).name] = ((ROOT / src).read_bytes(), mode)
        add("LICENSE")
        add("deploy/README.md", "HOSTING.md")
        files["THIRD-PARTY-LICENSES.txt"] = (third_party(env).encode(), 0o644)
        if goos == "linux":
            for f in ("reirista.service", "reirista-backup.service", "reirista-backup.timer", "reirista.env.example"):
                add("deploy/systemd/" + f)
            add("deploy/systemd/install.sh", mode=0o755)
            add("deploy/Caddyfile.native"); add("deploy/Caddyfile.native-legacy")
        else:
            add("deploy/env.desktop.example", "env.example")
        top = "reirista-%s-%s" % (version, name)
        if goos == "windows":
            arc = dest / (top + ".zip")
            with zipfile.ZipFile(arc, "w", zipfile.ZIP_DEFLATED, compresslevel=9) as z:
                for n, (data, mode) in sorted(files.items()):
                    zi = zipfile.ZipInfo(top + "/" + n, time.gmtime(when)[:6])
                    zi.compress_type, zi.external_attr = zipfile.ZIP_DEFLATED, (0o100000 | mode) << 16
                    z.writestr(zi, data)
        else:
            arc = dest / (top + ".tar.gz")
            with open(arc, "wb") as f, gzip.GzipFile("", "wb", 9, f, mtime=0) as gz, \
                    tarfile.open(fileobj=gz, mode="w", format=tarfile.USTAR_FORMAT) as t:
                for n, (data, mode) in sorted(files.items()):
                    ti = tarfile.TarInfo(top + "/" + n)
                    ti.size, ti.mode, ti.mtime = len(data), mode, when
                    t.addfile(ti, io.BytesIO(data))
        h = hashlib.sha256(arc.read_bytes()).hexdigest()
        sums.append("%s  %s\n" % (h, arc.name))
        print("%-50s %5.1f MB" % (arc.name, arc.stat().st_size / 1e6), flush=True)
    (dest / "SHA256SUMS").write_text("".join(sorted(sums, key=lambda s: s[66:])))
    print("in", dest)


main()
