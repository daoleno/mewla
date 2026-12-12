# Repo map

Ask for a map of any repository and get one page that explains it, readable on a phone or a wide screen.

> map this repo ~/code/shop
>
> map this repo https://github.com/casey/just

The reply names the page's path; tap it to open. A mid-size repository takes a
few minutes. Asking again later redoes only what changed.

## What the page shows

1. **What it is**: what the repository does, its stack, how to run and ship
   it.
2. **Architecture**: modules as boxes sized by code lines, with real imports
   between them as arrows. Tap a box for what the module does and its key
   files.
3. **Key flows**: two to four journeys through the code, each step with its
   line. Tap a location to read it.
4. **Where change happens**: large, often-changed files, busy modules, who
   works where, recent commits.
5. **Where to start**: the ten files to read first and a glossary.

Sizes, arrows and history are measured from the files and git history. Names,
layers, flows and explanations are written by an agent, and every place it
cites is checked against the code; a citation that does not hold shows as
broken. Imports are read for Go, JavaScript, TypeScript, Python, Rust, Kotlin,
Java and C/C++.

The page is written in the language you asked in (English and Chinese
headings); code, paths and commands are never translated.

## Where it lives

Each map is one folder under `~/.mewla/repo-maps/`. `index.html` is the page:
one file that works offline, in light and dark. A repository named by URL is
cloned into the map folder. Mapping only reads: it never writes into the
repository and runs no build tool.

Mewla installs a `repo-map` Skill for Claude Code, Codex, Pi, OpenCode, Grok
and Antigravity. It is listed under **Extensions** with your other Skills. A
copy you delete stays deleted; a copy you edit stays as you edited it.

By hand:

```sh
mewla repo-map scan <folder|URL>    # observe the repository into its map folder
mewla repo-map render <map folder>  # check map.json against the code, write index.html
```
