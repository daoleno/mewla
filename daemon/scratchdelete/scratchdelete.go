// Package scratchdelete decides whether a Bash command only deletes what a
// delegated Worker itself owns: files in its own scratch directory, or its own
// git worktree. Claude Code asks about `rm -rf "$(cat file)"` even in
// bypassPermissions ("Dangerous rm operation on possibly-empty variable path"),
// and no permission rule or PreToolUse answer removes that question; only the
// PermissionRequest hook can. Brain approved every such request inside the
// Worker's own scratch, so the daemon answers it instead.
//
// Evaluate is deliberately narrow. It accepts a command only when every
// statement is one it fully understands (rm, rmdir, unlink, git worktree
// remove, true, :, echo, joined by && || ; or newlines), every word expands
// from the few variables the Worker's scratch defines or from $(cat <file in
// scratch>), and every deletion target resolves, symlinks followed, inside the
// Worker's own scratch or worktree. Anything else is not allowed here and goes
// to Brain unchanged.
package scratchdelete

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// maxCatBytes bounds the file a $(cat file) may read.
const maxCatBytes = 64 << 10

// maxGlobMatches bounds one glob's expansion.
const maxGlobMatches = 1000

// Scope is what one Worker owns.
type Scope struct {
	// Vars are the variables a command may expand. A name not listed (or listed
	// empty) makes the command unresolvable.
	Vars map[string]string
	// Scratch is the Worker's scratch directory. Deleting inside it is allowed;
	// deleting the directory itself is not.
	Scratch string
	// Worktrees are the Worker's own git worktrees. Each one, and anything in
	// it, may be deleted.
	Worktrees []string
}

// Verdict is the outcome of Evaluate.
type Verdict struct {
	// Allow is true when every statement was understood and every deletion
	// target is inside the Worker's own scratch or worktree.
	Allow bool
	// Targets are the resolved paths the command deletes (symlinks followed).
	Targets []string
	// Reason says why Allow is false.
	Reason string
}

type evaluator struct {
	scope     Scope
	scratch   string
	worktrees []string
	targets   map[string]bool
}

func newEvaluator(scope Scope) (*evaluator, error) {
	e := &evaluator{scope: scope, targets: map[string]bool{}}
	scratch, err := realPath(scope.Scratch)
	if err != nil || scratch == "/" {
		return nil, refuse("the Worker's scratch directory is unknown")
	}
	e.scratch = scratch
	for _, wt := range scope.Worktrees {
		if real, err := realPath(wt); err == nil && real != "/" {
			e.worktrees = append(e.worktrees, real)
		}
	}
	return e, nil
}

type refusal struct{ reason string }

func (r refusal) Error() string { return r.reason }

func refuse(format string, args ...any) error {
	return refusal{reason: fmt.Sprintf(format, args...)}
}

// Evaluate reports whether command deletes only inside scope.
func Evaluate(command string, scope Scope) Verdict {
	if runtime.GOOS == "windows" {
		return Verdict{Reason: "not supported on Windows"}
	}
	e, err := newEvaluator(scope)
	if err != nil {
		return Verdict{Reason: err.Error()}
	}
	file, err := parse(command)
	if err != nil {
		return Verdict{Reason: err.Error()}
	}
	for _, stmt := range file.Stmts {
		if err := e.stmt(stmt); err != nil {
			return Verdict{Reason: err.Error()}
		}
	}
	if len(e.targets) == 0 {
		return Verdict{Reason: "the command deletes nothing"}
	}
	targets := make([]string, 0, len(e.targets))
	for target := range e.targets {
		targets = append(targets, target)
	}
	sort.Strings(targets)
	return Verdict{Allow: true, Targets: targets}
}

// WorktreeAdds returns the directories `git worktree add` in command would
// create directly under root and that do not exist yet. A Worker owns those.
func WorktreeAdds(command string, scope Scope, root string) []string {
	if runtime.GOOS == "windows" {
		return nil
	}
	realRoot, err := realPath(root)
	if err != nil || realRoot == "/" {
		return nil
	}
	file, err := parse(command)
	if err != nil {
		return nil
	}
	e, err := newEvaluator(scope)
	if err != nil {
		return nil
	}
	var out []string
	var walk func(*syntax.Stmt)
	walk = func(stmt *syntax.Stmt) {
		if stmt == nil {
			return
		}
		switch cmd := stmt.Cmd.(type) {
		case *syntax.BinaryCmd:
			walk(cmd.X)
			walk(cmd.Y)
		case *syntax.CallExpr:
			if len(cmd.Assigns) > 0 {
				return
			}
			args, err := e.fields(cmd.Args, false)
			if err != nil {
				return
			}
			if path := worktreeAddPath(args); path != "" {
				resolved, err := realPath(path)
				if err != nil || filepath.Dir(resolved) != realRoot {
					return
				}
				if _, err := os.Lstat(resolved); !errors.Is(err, os.ErrNotExist) {
					// Already there: it may be another Worker's.
					return
				}
				out = append(out, resolved)
			}
		}
	}
	for _, stmt := range file.Stmts {
		walk(stmt)
	}
	return out
}

// worktreeAddPath is the directory argument of `git [-C dir] worktree add
// [options] <path> [<commit-ish>]`, or "".
func worktreeAddPath(args []string) string {
	i := 0
	if len(args) == 0 || args[0] != "git" {
		return ""
	}
	i++
	for i+1 < len(args) && args[i] == "-C" {
		i += 2
	}
	if i+1 >= len(args) || args[i] != "worktree" || args[i+1] != "add" {
		return ""
	}
	for i += 2; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-b" || arg == "-B":
			i++
		case arg == "--":
			if i+1 < len(args) {
				return args[i+1]
			}
			return ""
		case strings.HasPrefix(arg, "-"):
		default:
			return arg
		}
	}
	return ""
}

func parse(command string) (*syntax.File, error) {
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(command), "")
	if err != nil {
		return nil, refuse("the command does not parse: %v", err)
	}
	return file, nil
}

func (e *evaluator) stmt(stmt *syntax.Stmt) error {
	if stmt == nil || stmt.Cmd == nil {
		return refuse("an empty statement")
	}
	if stmt.Background || stmt.Coprocess || stmt.Negated || len(stmt.Redirs) > 0 {
		return refuse("a statement runs in the background, is negated or redirects")
	}
	switch cmd := stmt.Cmd.(type) {
	case *syntax.BinaryCmd:
		if cmd.Op != syntax.AndStmt && cmd.Op != syntax.OrStmt {
			return refuse("a pipe")
		}
		if err := e.stmt(cmd.X); err != nil {
			return err
		}
		return e.stmt(cmd.Y)
	case *syntax.CallExpr:
		return e.call(cmd)
	}
	return refuse("a construct other than a plain command (subshell, loop, condition, function)")
}

func (e *evaluator) call(call *syntax.CallExpr) error {
	if len(call.Assigns) > 0 {
		return refuse("a variable assignment")
	}
	if len(call.Args) == 0 {
		return refuse("a command without a name")
	}
	args, err := e.fields(call.Args, true)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return refuse("a command without a name")
	}
	name := args[0]
	if name != strings.TrimSpace(name) || strings.ContainsAny(name, "/\\") {
		return refuse("command %q is not a bare name", name)
	}
	switch name {
	case "true", ":", "echo":
		return nil
	case "rm":
		return e.remove(args[1:], "rRfvd", []string{"--recursive", "--force", "--verbose", "--dir", "--one-file-system"})
	case "rmdir":
		return e.remove(args[1:], "v", []string{"--verbose", "--ignore-fail-on-non-empty"})
	case "unlink":
		return e.remove(args[1:], "", nil)
	case "git":
		return e.gitWorktreeRemove(args[1:])
	}
	return refuse("command %q is not one that only deletes", name)
}

// remove checks the targets of rm, rmdir or unlink. shortFlags are the allowed
// single-letter options and longFlags the allowed long ones; anything else
// (-p, -i, --preserve-root=…) is not understood.
func (e *evaluator) remove(args []string, shortFlags string, longFlags []string) error {
	endOptions := false
	for _, arg := range args {
		if !endOptions && arg == "--" {
			endOptions = true
			continue
		}
		if !endOptions && strings.HasPrefix(arg, "-") && arg != "-" {
			if strings.HasPrefix(arg, "--") {
				ok := false
				for _, long := range longFlags {
					ok = ok || arg == long
				}
				if !ok {
					return refuse("option %q is not understood", arg)
				}
				continue
			}
			for _, letter := range arg[1:] {
				if !strings.ContainsRune(shortFlags, letter) {
					return refuse("option %q is not understood", arg)
				}
			}
			continue
		}
		if err := e.target(arg); err != nil {
			return err
		}
	}
	return nil
}

func (e *evaluator) gitWorktreeRemove(args []string) error {
	if len(args) < 3 || args[0] != "worktree" || args[1] != "remove" {
		return refuse("git is only understood as `git worktree remove`")
	}
	var path string
	for _, arg := range args[2:] {
		switch {
		case arg == "-f" || arg == "--force":
		case strings.HasPrefix(arg, "-"):
			return refuse("option %q is not understood", arg)
		case path != "":
			return refuse("git worktree remove takes one path")
		default:
			path = arg
		}
	}
	real, err := e.resolve(path)
	if err != nil {
		return err
	}
	for _, wt := range e.worktrees {
		if real == wt {
			e.targets[real] = true
			return nil
		}
	}
	return refuse("%s is not one of the Worker's own worktrees", real)
}

// target resolves one deletion target and requires it inside the Worker's own
// scratch or worktree.
func (e *evaluator) target(path string) error {
	real, err := e.resolve(path)
	if err != nil {
		return err
	}
	if !e.owned(real) {
		return refuse("%s is outside the Worker's own scratch and worktrees", real)
	}
	e.targets[real] = true
	return nil
}

func (e *evaluator) owned(real string) bool {
	if e.scratch != "" && strings.HasPrefix(real, e.scratch+"/") {
		return true
	}
	for _, wt := range e.worktrees {
		if real == wt || strings.HasPrefix(real, wt+"/") {
			return true
		}
	}
	return false
}

// resolve checks a path is a plain absolute path and returns it with symlinks
// followed. The part that does not exist yet is kept as written.
func (e *evaluator) resolve(path string) (string, error) {
	if path == "" {
		return "", refuse("an empty path")
	}
	return realPath(path)
}

// realPath is path made absolute and symlink-free, as far as it exists. A path
// that is relative, holds "..", NUL or a control byte, or ends in a symlink it
// cannot follow is an error.
func realPath(path string) (string, error) {
	if path == "" || !strings.HasPrefix(path, "/") {
		return "", refuse("path %q is not absolute", path)
	}
	for _, r := range path {
		if r < 0x20 || r == 0x7f {
			return "", refuse("path %q holds a control character", path)
		}
	}
	for _, part := range strings.Split(path, "/") {
		if part == ".." {
			return "", refuse("path %q holds ..", path)
		}
	}
	clean := filepath.Clean(path)
	existing, rest := clean, ""
	for {
		_, err := os.Lstat(existing)
		if err == nil {
			real, err := filepath.EvalSymlinks(existing)
			if err != nil {
				return "", refuse("path %q: %v", path, err)
			}
			if rest == "" {
				return real, nil
			}
			return filepath.Join(real, rest), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", refuse("path %q: %v", path, err)
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return "", refuse("path %q has no existing ancestor", path)
		}
		rest = filepath.Join(filepath.Base(existing), rest)
		existing = parent
	}
}

// piece is one stretch of an expanded word.
type piece struct {
	text string
	// literal is text the shell would read as glob syntax (an unquoted
	// literal), as opposed to text that is data.
	literal bool
}

// fields expands the words of a command into its argument list. A word with an
// unquoted glob expands to the files it matches (when globs is true).
func (e *evaluator) fields(words []*syntax.Word, globs bool) ([]string, error) {
	var out []string
	for _, word := range words {
		pieces, err := e.word(word)
		if err != nil {
			return nil, err
		}
		var text strings.Builder
		var pattern strings.Builder
		glob := false
		for _, p := range pieces {
			text.WriteString(p.text)
			if p.literal && strings.ContainsAny(p.text, "*?[") {
				glob = true
			}
			for _, r := range p.text {
				if !p.literal && strings.ContainsRune(`*?[]\`, r) {
					pattern.WriteByte('\\')
				}
				pattern.WriteRune(r)
			}
		}
		if !glob {
			out = append(out, text.String())
			continue
		}
		if !globs {
			return nil, refuse("a glob where none is understood")
		}
		literalPrefix := pattern.String()
		if !strings.HasPrefix(literalPrefix, "/") || strings.Contains(literalPrefix, "..") {
			return nil, refuse("glob %q is not an absolute path without ..", literalPrefix)
		}
		matches, err := filepath.Glob(literalPrefix)
		if err != nil {
			return nil, refuse("glob %q: %v", literalPrefix, err)
		}
		if len(matches) > maxGlobMatches {
			return nil, refuse("glob %q matches more than %d files", literalPrefix, maxGlobMatches)
		}
		if len(matches) == 0 {
			// The shell keeps the pattern as the argument; rm names no file.
			matches = []string{text.String()}
		}
		out = append(out, matches...)
	}
	return out, nil
}

// word expands one word to its pieces.
func (e *evaluator) word(word *syntax.Word) ([]piece, error) {
	var out []piece
	for _, part := range word.Parts {
		more, err := e.part(part, false)
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	return out, nil
}

func (e *evaluator) part(part syntax.WordPart, quoted bool) ([]piece, error) {
	switch p := part.(type) {
	case *syntax.Lit:
		if strings.Contains(p.Value, `\`) {
			return nil, refuse("a backslash in a word")
		}
		if !quoted && (strings.HasPrefix(p.Value, "~") || strings.ContainsAny(p.Value, "{}")) {
			return nil, refuse("tilde or brace expansion")
		}
		return []piece{{text: p.Value, literal: !quoted}}, nil
	case *syntax.SglQuoted:
		if p.Dollar {
			return nil, refuse("a $'…' string")
		}
		return []piece{{text: p.Value}}, nil
	case *syntax.DblQuoted:
		if p.Dollar {
			return nil, refuse("a $\"…\" string")
		}
		var out []piece
		for _, inner := range p.Parts {
			more, err := e.part(inner, true)
			if err != nil {
				return nil, err
			}
			out = append(out, more...)
		}
		if len(out) == 0 {
			return nil, refuse("an empty string")
		}
		return out, nil
	case *syntax.ParamExp:
		value, err := e.param(p)
		if err != nil {
			return nil, err
		}
		return e.dataPiece(value, quoted)
	case *syntax.CmdSubst:
		value, err := e.catSubstitution(p)
		if err != nil {
			return nil, err
		}
		return e.dataPiece(value, quoted)
	}
	return nil, refuse("an expansion that is not understood (%T)", part)
}

// dataPiece is the value of an expansion. Outside quotes the shell would split
// it at white space and read glob syntax in it, so a value with either is not
// resolvable here.
func (e *evaluator) dataPiece(value string, quoted bool) ([]piece, error) {
	if value == "" {
		return nil, refuse("an expansion is empty")
	}
	if !quoted && strings.ContainsAny(value, " \t\n*?[") {
		return nil, refuse("an unquoted expansion with white space or glob characters")
	}
	return []piece{{text: value}}, nil
}

func (e *evaluator) param(p *syntax.ParamExp) (string, error) {
	if p.Excl || p.Length || p.Width || p.Index != nil || p.Slice != nil || p.Repl != nil || p.Names != 0 || p.Exp != nil || p.Param == nil {
		return "", refuse("a parameter expansion other than $NAME or ${NAME}")
	}
	value := e.scope.Vars[p.Param.Value]
	if strings.TrimSpace(value) == "" {
		return "", refuse("$%s is not set to a known scratch path", p.Param.Value)
	}
	return value, nil
}

// catSubstitution evaluates $(cat <file>) for a file inside the Worker's own
// scratch or worktree, the one substitution Workers write for their cleanup.
func (e *evaluator) catSubstitution(sub *syntax.CmdSubst) (string, error) {
	if len(sub.Stmts) != 1 {
		return "", refuse("a command substitution other than $(cat file)")
	}
	stmt := sub.Stmts[0]
	call, ok := stmt.Cmd.(*syntax.CallExpr)
	if !ok || stmt.Background || stmt.Negated || len(stmt.Redirs) > 0 || len(call.Assigns) > 0 || len(call.Args) != 2 {
		return "", refuse("a command substitution other than $(cat file)")
	}
	args, err := e.fields(call.Args, false)
	if err != nil || len(args) != 2 || args[0] != "cat" {
		return "", refuse("a command substitution other than $(cat file)")
	}
	real, err := e.resolve(args[1])
	if err != nil {
		return "", err
	}
	if !e.owned(real) {
		return "", refuse("$(cat %s) reads outside the Worker's own scratch", real)
	}
	f, err := os.Open(real)
	if err != nil {
		return "", refuse("$(cat %s): %v", real, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", refuse("$(cat %s) is not a regular file", real)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxCatBytes+1))
	if err != nil || len(raw) > maxCatBytes {
		return "", refuse("$(cat %s) is unreadable or larger than %d bytes", real, maxCatBytes)
	}
	// Command substitution drops trailing newlines.
	return strings.TrimRight(string(raw), "\n"), nil
}
