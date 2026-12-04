package repomap

import (
	"path"
	"strings"
)

// language is how one source language is counted: its line comments and its
// block comment, if any. Config and docs are listed but carry no code lines.
type language struct {
	name   string
	line   []string
	block  [2]string
	config bool
}

var (
	cLike    = language{line: []string{"//"}, block: [2]string{"/*", "*/"}}
	hashLike = language{line: []string{"#"}}
)

func lang(name string, base language) language {
	base.name = name
	return base
}

var languagesByExt = map[string]language{
	".go":      lang("Go", cLike),
	".ts":      lang("TypeScript", cLike),
	".tsx":     lang("TypeScript", cLike),
	".mts":     lang("TypeScript", cLike),
	".cts":     lang("TypeScript", cLike),
	".js":      lang("JavaScript", cLike),
	".jsx":     lang("JavaScript", cLike),
	".mjs":     lang("JavaScript", cLike),
	".cjs":     lang("JavaScript", cLike),
	".vue":     lang("Vue", cLike),
	".svelte":  lang("Svelte", cLike),
	".py":      lang("Python", hashLike),
	".rs":      lang("Rust", cLike),
	".kt":      lang("Kotlin", cLike),
	".kts":     lang("Kotlin", cLike),
	".java":    lang("Java", cLike),
	".scala":   lang("Scala", cLike),
	".swift":   lang("Swift", cLike),
	".m":       lang("Objective-C", cLike),
	".mm":      lang("Objective-C", cLike),
	".c":       lang("C", cLike),
	".h":       lang("C", cLike),
	".cc":      lang("C++", cLike),
	".cpp":     lang("C++", cLike),
	".cxx":     lang("C++", cLike),
	".hpp":     lang("C++", cLike),
	".hh":      lang("C++", cLike),
	".cs":      lang("C#", cLike),
	".fs":      lang("F#", language{line: []string{"//"}, block: [2]string{"(*", "*)"}}),
	".rb":      lang("Ruby", hashLike),
	".php":     lang("PHP", language{line: []string{"//", "#"}, block: [2]string{"/*", "*/"}}),
	".dart":    lang("Dart", cLike),
	".zig":     lang("Zig", language{line: []string{"//"}}),
	".lua":     lang("Lua", language{line: []string{"--"}, block: [2]string{"--[[", "]]"}}),
	".ex":      lang("Elixir", hashLike),
	".exs":     lang("Elixir", hashLike),
	".erl":     lang("Erlang", language{line: []string{"%"}}),
	".hs":      lang("Haskell", language{line: []string{"--"}, block: [2]string{"{-", "-}"}}),
	".ml":      lang("OCaml", language{block: [2]string{"(*", "*)"}}),
	".clj":     lang("Clojure", language{line: []string{";"}}),
	".sh":      lang("Shell", hashLike),
	".bash":    lang("Shell", hashLike),
	".zsh":     lang("Shell", hashLike),
	".ps1":     lang("PowerShell", hashLike),
	".sql":     lang("SQL", language{line: []string{"--"}, block: [2]string{"/*", "*/"}}),
	".css":     lang("CSS", language{block: [2]string{"/*", "*/"}}),
	".scss":    lang("CSS", cLike),
	".less":    lang("CSS", cLike),
	".html":    lang("HTML", language{block: [2]string{"<!--", "-->"}}),
	".proto":   lang("Protobuf", cLike),
	".graphql": lang("GraphQL", hashLike),
	".tf":      lang("Terraform", language{line: []string{"#", "//"}, block: [2]string{"/*", "*/"}}),
	".nix":     lang("Nix", hashLike),
	".yaml":    {name: "YAML", line: []string{"#"}, config: true},
	".yml":     {name: "YAML", line: []string{"#"}, config: true},
	".toml":    {name: "TOML", line: []string{"#"}, config: true},
	".json":    {name: "JSON", config: true},
	".md":      {name: "Markdown", config: true},
	".mdx":     {name: "Markdown", config: true},
}

// languageFor is the language of a repository path, by extension or by a
// well-known name.
func languageFor(p string) (language, bool) {
	base := path.Base(p)
	switch base {
	case "Dockerfile", "Makefile", "Justfile", "Rakefile", "Gemfile":
		return language{name: base, line: []string{"#"}, config: true}, true
	}
	if strings.HasPrefix(base, "Dockerfile.") {
		return language{name: "Dockerfile", line: []string{"#"}, config: true}, true
	}
	l, ok := languagesByExt[strings.ToLower(path.Ext(base))]
	return l, ok
}

// countLines gives a file's code lines (not blank, not only a comment) and
// all its lines. Comment detection is line based: a block comment that opens
// after code on the same line still counts that line as code.
func countLines(content []byte, l language) (code, lines int) {
	inBlock := false
	text := string(content)
	for len(text) > 0 {
		var current string
		if index := strings.IndexByte(text, '\n'); index >= 0 {
			current, text = text[:index], text[index+1:]
		} else {
			current, text = text, ""
		}
		lines++
		trimmed := strings.TrimSpace(current)
		if inBlock {
			if l.block[1] != "" {
				if end := strings.Index(trimmed, l.block[1]); end >= 0 {
					inBlock = false
					if strings.TrimSpace(trimmed[end+len(l.block[1]):]) != "" {
						code++
					}
				}
			}
			continue
		}
		if trimmed == "" {
			continue
		}
		comment := false
		for _, prefix := range l.line {
			if strings.HasPrefix(trimmed, prefix) {
				comment = true
				break
			}
		}
		if comment {
			continue
		}
		if l.block[0] != "" && strings.HasPrefix(trimmed, l.block[0]) {
			rest := trimmed[len(l.block[0]):]
			if end := strings.Index(rest, l.block[1]); end >= 0 {
				if strings.TrimSpace(rest[end+len(l.block[1]):]) != "" {
					code++
				}
				continue
			}
			inBlock = true
			continue
		}
		code++
	}
	return code, lines
}
