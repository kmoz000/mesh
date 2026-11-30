#!/usr/bin/env python3
"""Hash all source inputs that define a cameshd release and its web installer."""

import hashlib
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent


def input_paths():
    paths = list((ROOT / "cmd").rglob("*.go"))
    paths.extend((ROOT / "internal").rglob("*.go"))
    paths.extend(
        ROOT / name
        for name in (
            "go.mod",
            "internal/predict/rule_student.bundle",
            "LICENSE",
            "install/files/etc/init.d/wmeshd",
            "install/files/etc/init.d/wmeshd-root-ap",
            "install/files/etc/config/wmesh",
            "install/files/usr/libexec/wmeshd-root-ap",
            "tools/release-build.sh",
            "tools/release-input-digest.py",
            "web/public/install/get.sh",
        )
    )
    return sorted(paths, key=lambda path: path.relative_to(ROOT).as_posix())


def digest():
    sha = hashlib.sha256()
    for path in input_paths():
        relative = path.relative_to(ROOT).as_posix().encode()
        contents = path.read_bytes()
        sha.update(len(relative).to_bytes(4, "big"))
        sha.update(relative)
        sha.update(len(contents).to_bytes(8, "big"))
        sha.update(contents)
    return sha.hexdigest()


if __name__ == "__main__":
    print(digest())
