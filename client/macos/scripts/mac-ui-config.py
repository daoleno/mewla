#!/usr/bin/env python3
"""The Mac's nsh.json, in a build's copy of client/ui: mac-ui-config.py <nsh.json> <density.json> [version].

density.json's type sizes go over nsh.json's for the names it has, and every other size stays. package.sh and the warm
loop's remote.sh both build from this.
"""
import json
import sys


def mac_config(config: dict, density: dict, version: str = "") -> dict:
    sizes = config.setdefault("tailwind", {}).setdefault("fontSize", {})
    strangers = sorted(set(density["fontSize"]) - set(sizes))
    if strangers:
        raise ValueError(f"density.json names sizes nsh.json does not have: {', '.join(strangers)}")
    sizes.update(density["fontSize"])
    if version:
        config["version"] = version
    return config


def main(path: str, density: str, version: str = "") -> None:
    with open(path, encoding="utf-8") as file:
        config = json.load(file)
    with open(density, encoding="utf-8") as file:
        overrides = json.load(file)
    config = mac_config(config, overrides, version)
    with open(path, "w", encoding="utf-8") as file:
        json.dump(config, file, indent=2)


if __name__ == "__main__":
    try:
        main(*sys.argv[1:4])
    except ValueError as error:
        sys.exit(f"mac-ui-config: {error}")
