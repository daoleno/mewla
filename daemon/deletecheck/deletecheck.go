// Package deletecheck finds, in a shell command, a delete of a whole place that
// nobody means to delete. It is the one thing Mewla says no to when it answers
// a permission prompt itself, in a Session that runs without them.
//
// The places:
//
//   - /, the directory homes live in, and any home folder
//   - each folder directly in the home folder
//   - ~/.mewla and the daemon's state directory, each thing directly under
//     them, and anything under brain/state, secrets, keys and work/calendar
//   - the root of a git checkout, or its .git, unless it is the Session's own
//     worktree
//   - a folder that holds git checkouts, one or two levels down
//   - another Session's scratch directory
//
// A target is refused when it is one of them, is everything in one of them
// (place/*), or holds one of them. What the Session owns, its scratch and its
// worktrees, is its to delete.
//
// What cannot be read (an unknown variable, a command substitution, a script)
// is not refused, nor is what deletes by other means (git clean, mv, rsync
// --delete): the same agent can delete from a script without a prompt, so
// asking about it protects nothing.
package deletecheck

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"
)

const (
	// maxMatches bounds one glob's expansion and one loop's items.
	maxMatches = 2000
	// maxDepth bounds scripts inside scripts.
	maxDepth = 4
	// maxListed bounds the folders looked into for checkouts.
	maxListed = 4000
)

// lookTime bounds what one command is looked up on disk: a glob that takes
// longer counts as one that cannot be read.
var lookTime = 500 * time.Millisecond

// Places is what a command is checked against.
type Places struct {
	// Home is the user's home folder.
	Home string
	// State are Mewla's state directories (~/.mewla and the daemon's).
	State []string
	// ScratchRoots are the directories Sessions' scratch folders sit in.
	ScratchRoots []string
	// Own is what this Session made or was given: its scratch and worktrees.
	Own []string
	// Cwd is where the command runs, "" when unknown.
	Cwd string
	// Env is what the command may expand from its environment.
	Env map[string]string
}

// Refused reports whether command deletes a protected place, and if so says
// which in words the agent reads.
func Refused(command string, places Places) (reason string, refused bool) {
	if runtime.GOOS == "windows" {
		return "", false
	}
	c := run(command, places)
	return c.reason, c.reason != ""
}

// WorktreeAdds are the directories `git worktree add` in command would make
// under root that are not there yet: the Session owns those.
func WorktreeAdds(command string, places Places, root string) []string {
	if runtime.GOOS == "windows" || root == "" {
		return nil
	}
	var out []string
	for _, path := range run(command, places).added {
		real := resolve(path, true)
		if !within(real, resolve(root, true)) {
			continue
		}
		if _, err := os.Lstat(real); errors.Is(err, os.ErrNotExist) {
			out = append(out, real)
		}
	}
	return out
}

func run(command string, places Places) *checker {
	c := &checker{places: places, deadline: time.Now().Add(lookTime)}
	vars := map[string]string{}
	for name, value := range places.Env {
		vars[name] = value
	}
	if places.Home != "" {
		vars["HOME"] = places.Home
	}
	c.script(command, &state{cwd: places.Cwd, vars: vars}, 0)
	return c
}

type checker struct {
	places   Places
	deadline time.Time
	reason   string
	// added are the paths given to `git worktree add`.
	added []string
}

// state is what the shell would hold where a statement runs.
type state struct {
	cwd  string
	vars map[string]string
}

func (s *state) fork() *state {
	vars := make(map[string]string, len(s.vars))
	for name, value := range s.vars {
		vars[name] = value
	}
	return &state{cwd: s.cwd, vars: vars}
}

func parse(text string) ([]*syntax.Stmt, error) {
	var stmts []*syntax.Stmt
	err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Stmts(strings.NewReader(text), func(stmt *syntax.Stmt) bool {
		stmts = append(stmts, stmt)
		return true
	})
	return stmts, err
}

func (c *checker) script(text string, s *state, depth int) {
	if depth > maxDepth {
		return
	}
	stmts, err := parse(text)
	if err != nil {
		// The person's shell may be zsh, whose own syntax this parser does not
		// read. Each line that does parse is still checked.
		lines := strings.Split(text, "\n")
		if len(lines) == 1 {
			lines = strings.Split(text, ";")
		}
		if len(lines) > 1 {
			for _, line := range lines {
				c.script(line, s, depth+1)
			}
			return
		}
	}
	for _, stmt := range stmts {
		c.stmt(stmt, s, depth)
	}
}

func (c *checker) stmt(stmt *syntax.Stmt, s *state, depth int) {
	if stmt == nil || c.reason != "" {
		return
	}
	// A heredoc or a command substitution anywhere in the statement runs too.
	for _, redir := range stmt.Redirs {
		c.substitutions(redir.Word, s, depth)
		if redir.Hdoc != nil && shellReads(stmt) {
			if text, ok := c.literal(redir.Hdoc, s); ok {
				c.script(text, s.fork(), depth+1)
			}
		}
	}
	switch cmd := stmt.Cmd.(type) {
	case *syntax.CallExpr:
		c.call(cmd, s, depth)
	case *syntax.DeclClause:
		for _, assign := range cmd.Args {
			c.assign(assign, s, depth)
		}
	case *syntax.BinaryCmd:
		if cmd.Op == syntax.Pipe || cmd.Op == syntax.PipeAll {
			c.stmt(cmd.X, s.fork(), depth)
			c.stmt(cmd.Y, s.fork(), depth)
			return
		}
		c.stmt(cmd.X, s, depth)
		c.stmt(cmd.Y, s, depth)
	case *syntax.Subshell:
		c.stmts(cmd.Stmts, s.fork(), depth)
	case *syntax.Block:
		c.stmts(cmd.Stmts, s, depth)
	case *syntax.IfClause:
		for clause := cmd; clause != nil; clause = clause.Else {
			c.stmts(clause.Cond, s, depth)
			c.stmts(clause.Then, s.fork(), depth)
		}
	case *syntax.WhileClause:
		c.stmts(cmd.Cond, s, depth)
		c.stmts(cmd.Do, s.fork(), depth)
	case *syntax.ForClause:
		c.loop(cmd, s, depth)
	case *syntax.CaseClause:
		for _, item := range cmd.Items {
			c.stmts(item.Stmts, s.fork(), depth)
		}
	case *syntax.FuncDecl:
		c.stmt(cmd.Body, s.fork(), depth)
	case *syntax.TimeClause:
		c.stmt(cmd.Stmt, s, depth)
	case *syntax.CoprocClause:
		c.stmt(cmd.Stmt, s.fork(), depth)
	}
}

func (c *checker) stmts(stmts []*syntax.Stmt, s *state, depth int) {
	for _, stmt := range stmts {
		c.stmt(stmt, s, depth)
	}
}

// loop runs a for loop's body once per item it can read.
func (c *checker) loop(cmd *syntax.ForClause, s *state, depth int) {
	iter, ok := cmd.Loop.(*syntax.WordIter)
	if !ok {
		c.stmts(cmd.Do, s.fork(), depth)
		return
	}
	var items []string
	readable := len(iter.Items) > 0
	for _, word := range iter.Items {
		c.substitutions(word, s, depth)
		fields, ok := c.fields(word, s)
		if !ok {
			readable = false
			continue
		}
		for _, f := range fields {
			items = append(items, f.text)
		}
	}
	if !readable || len(items) > maxMatches {
		body := s.fork()
		delete(body.vars, iter.Name.Value)
		c.stmts(cmd.Do, body, depth)
		return
	}
	for _, item := range items {
		body := s.fork()
		body.vars[iter.Name.Value] = item
		c.stmts(cmd.Do, body, depth)
	}
}

// substitutions checks the commands inside a word's $(…) and <(…).
func (c *checker) substitutions(node syntax.Node, s *state, depth int) {
	if node == nil {
		return
	}
	if word, ok := node.(*syntax.Word); ok && word == nil {
		return
	}
	syntax.Walk(node, func(n syntax.Node) bool {
		switch sub := n.(type) {
		case *syntax.CmdSubst:
			c.stmts(sub.Stmts, s.fork(), depth)
			return false
		case *syntax.ProcSubst:
			c.stmts(sub.Stmts, s.fork(), depth)
			return false
		}
		return true
	})
}

func (c *checker) assign(assign *syntax.Assign, s *state, depth int) {
	if assign == nil || assign.Name == nil {
		return
	}
	name := assign.Name.Value
	if assign.Value != nil {
		c.substitutions(assign.Value, s, depth)
	}
	if assign.Naked {
		return
	}
	if assign.Array != nil || assign.Index != nil {
		delete(s.vars, name)
		return
	}
	value := ""
	if assign.Value != nil {
		text, ok := c.literal(assign.Value, s)
		if !ok {
			delete(s.vars, name)
			return
		}
		value = text
	}
	if assign.Append {
		old, ok := s.vars[name]
		if !ok {
			return
		}
		value = old + value
	}
	s.vars[name] = value
}

func (c *checker) call(call *syntax.CallExpr, s *state, depth int) {
	if len(call.Args) == 0 {
		for _, assign := range call.Assigns {
			c.assign(assign, s, depth)
		}
		return
	}
	// A prefix assignment is the command's environment, not what its own words
	// expand from.
	for _, assign := range call.Assigns {
		if assign.Value != nil {
			c.substitutions(assign.Value, s, depth)
		}
	}
	var args []arg
	for _, word := range call.Args {
		c.substitutions(word, s, depth)
		fields, ok := c.fields(word, s)
		if !ok {
			args = append(args, arg{})
			continue
		}
		for _, f := range fields {
			args = append(args, arg{field: f, known: true})
		}
	}
	c.command(args, s, depth)
}

// arg is one argument of a command; known is false for one that cannot be read.
type arg struct {
	field
	known bool
}

func (c *checker) command(args []arg, s *state, depth int) {
	if len(args) == 0 || !args[0].known || c.reason != "" {
		return
	}
	name := filepath.Base(args[0].text)
	rest := args[1:]
	switch name {
	case "cd", "pushd":
		c.chdir(rest, s)
	case "popd":
		s.cwd = ""
	case "rm", "rmdir", "unlink", "shred":
		for _, target := range operands(rest) {
			c.target(target, s)
		}
	case "find":
		c.find(rest, s)
	case "git":
		c.git(rest, s)
	case "sh", "bash", "zsh", "dash":
		for i, a := range rest {
			if a.known && strings.HasPrefix(a.text, "-") && strings.HasSuffix(a.text, "c") && i+1 < len(rest) && rest[i+1].known {
				c.script(rest[i+1].text, s.fork(), depth+1)
				return
			}
		}
	case "eval":
		var text []string
		for _, a := range rest {
			if !a.known {
				return
			}
			text = append(text, a.text)
		}
		c.script(strings.Join(text, " "), s, depth+1)
	default:
		if options, ok := wrappers[name]; ok {
			c.command(unwrap(name, rest, options), s, depth)
		}
	}
}

// wrappers are commands that run the command after them, with their options
// that take a value of their own.
var wrappers = map[string]string{
	"sudo": "ugpChrDTU", "doas": "uC", "env": "uCS", "command": "", "builtin": "", "exec": "a",
	"nohup": "", "nice": "n", "ionice": "cnp", "timeout": "sk", "stdbuf": "ioe", "setsid": "",
	"time": "fo", "xargs": "adEILnPs",
}

// longValued are their long options that take the next word as a value.
var longValued = map[string][]string{
	"sudo":    {"--user", "--group", "--prompt", "--host", "--chroot", "--chdir", "--role", "--type", "--other-user", "--close-from", "--command-timeout"},
	"env":     {"--unset", "--chdir"},
	"timeout": {"--signal", "--kill-after"},
	"nice":    {"--adjustment"},
	"ionice":  {"--class", "--classdata", "--pid"},
	"stdbuf":  {"--input", "--output", "--error"},
	"time":    {"--output", "--format"},
	"xargs":   {"--arg-file", "--delimiter", "--max-args", "--max-procs", "--max-chars", "--max-lines"},
}

// takesNext reports whether an option's value is the next word.
func takesNext(wrapper, option, valued string) bool {
	if strings.HasPrefix(option, "--") {
		return slices.Contains(longValued[wrapper], option)
	}
	// Of options written together, the first that takes a value takes the
	// rest of the word, or the next one when it ends it.
	at := strings.IndexAny(option[1:], valued)
	return at >= 0 && at == len(option)-2
}

// unwrap is the command a wrapper runs.
func unwrap(name string, args []arg, valued string) []arg {
	skipDuration := name == "timeout"
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !a.known {
			return nil
		}
		switch {
		case a.text == "--":
			return args[i+1:]
		case strings.HasPrefix(a.text, "-") && len(a.text) > 1:
			if takesNext(name, a.text, valued) {
				i++
			}
		case name == "env" && strings.Contains(a.text, "="):
		case skipDuration:
			skipDuration = false
		default:
			return args[i:]
		}
	}
	return nil
}

// operands are a command's arguments that are not options.
func operands(args []arg) []arg {
	var out []arg
	options := true
	for _, a := range args {
		if options && a.known && a.text == "--" {
			options = false
			continue
		}
		if options && a.known && strings.HasPrefix(a.text, "-") && len(a.text) > 1 {
			continue
		}
		out = append(out, a)
	}
	return out
}

func (c *checker) chdir(args []arg, s *state) {
	targets := operands(args)
	if len(targets) == 0 {
		s.cwd = c.places.Home
		return
	}
	a := targets[0]
	if !a.known || a.text == "-" || a.glob {
		s.cwd = ""
		return
	}
	s.cwd = absolute(a.text, s.cwd)
}

// narrowing are find's tests: with one, it deletes what matches and not the
// whole of where it starts. -type is none: every file, or every folder.
var narrowing = []string{
	"-name", "-iname", "-path", "-ipath", "-wholename", "-regex", "-iregex", "-newer", "-mtime",
	"-mmin", "-atime", "-amin", "-ctime", "-cmin", "-size", "-user", "-group", "-perm", "-empty", "-inum",
	"-samefile", "-links", "-lname", "-ilname", "-anewer", "-cnewer",
}

func (c *checker) find(args []arg, s *state) {
	var starts []arg
	i := 0
	for i < len(args) && args[i].known && (args[i].text == "-H" || args[i].text == "-L" || args[i].text == "-P") {
		i++
	}
	for ; i < len(args); i++ {
		a := args[i]
		if a.known && (strings.HasPrefix(a.text, "-") || a.text == "(" || a.text == "!") {
			break
		}
		starts = append(starts, a)
	}
	deletes := false
	// A test after "!" takes all but what it names.
	not, negated := false, 0
	for ; i < len(args); i++ {
		a := args[i]
		if !a.known {
			continue
		}
		switch {
		case a.text == "!" || a.text == "-not":
			not = true
			continue
		case a.text == "(" && (not || negated > 0):
			not, negated = false, negated+1
			continue
		case a.text == ")" && negated > 0:
			negated--
			continue
		}
		for _, test := range narrowing {
			if a.text == test || (test == "-newer" && strings.HasPrefix(a.text, test)) {
				if !not && negated == 0 && !matchesAll(a.text, args[i+1:]) {
					return
				}
			}
		}
		if strings.HasPrefix(a.text, "-") {
			// The "!" went with this test.
			not = false
		}
		if a.text == "-delete" {
			deletes = true
		}
		if (a.text == "-exec" || a.text == "-execdir") && i+1 < len(args) && args[i+1].known && filepath.Base(args[i+1].text) == "rm" {
			deletes = true
		}
	}
	if !deletes {
		return
	}
	for _, start := range starts {
		if start.known && !start.glob {
			c.check(absolute(start.text, s.cwd), true)
			continue
		}
		c.target(start, s)
	}
}

// matchesAll reports a find test that every name passes, like -name '*'.
func matchesAll(test string, rest []arg) bool {
	if len(rest) == 0 || !rest[0].known {
		return false
	}
	switch test {
	case "-name", "-iname", "-path", "-ipath", "-wholename":
		return rest[0].text == "*" || rest[0].text == "**"
	case "-regex", "-iregex":
		return rest[0].text == ".*"
	}
	return false
}

// git checks `git worktree remove`, which deletes a checkout, and notes `git
// worktree add`, which makes one.
func (c *checker) git(args []arg, s *state) {
	cwd := s.cwd
	i := 0
	for i+1 < len(args) && args[i].known && (args[i].text == "-C" || args[i].text == "-c") {
		if args[i].text == "-C" {
			if !args[i+1].known {
				cwd = ""
			} else {
				cwd = absolute(args[i+1].text, cwd)
			}
		}
		i += 2
	}
	if i+1 >= len(args) || !args[i].known || !args[i+1].known || args[i].text != "worktree" {
		return
	}
	switch args[i+1].text {
	case "add":
		if path := addedPath(args[i+2:]); path != "" {
			if path = absolute(path, cwd); path != "" {
				c.added = append(c.added, path)
			}
		}
		return
	case "remove":
	default:
		return
	}
	for _, target := range operands(args[i+2:]) {
		c.target(target, &state{cwd: cwd, vars: s.vars})
	}
}

// addedPath is the directory argument of `git worktree add`, "" when it cannot
// be read.
func addedPath(args []arg) string {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case !a.known:
			// An option's value that cannot be read, or the path itself.
			return ""
		case a.text == "-b" || a.text == "-B":
			i++
		case a.text == "--" || strings.HasPrefix(a.text, "-"):
		default:
			return a.text
		}
	}
	return ""
}

// everything are the globs that name all a directory holds.
func everything(segment string) bool {
	switch segment {
	case "*", "**", ".*", ".??*", ".[!.]*", ".[^.]*", "..?*", "{}":
		return true
	}
	return false
}

// target checks one thing a command deletes.
func (c *checker) target(a arg, s *state) {
	if !a.known || a.text == "" {
		return
	}
	if !a.glob {
		c.check(absolute(a.text, s.cwd), strings.HasSuffix(a.text, "/") || strings.HasSuffix(a.text, "/."))
		return
	}
	pattern := absolute(a.pattern, s.cwd)
	if pattern == "" {
		return
	}
	dir, last := filepath.Split(strings.TrimRight(pattern, "/"))
	whole := everything(last)
	if whole {
		pattern = strings.TrimRight(dir, "/")
		if pattern == "" {
			pattern = "/"
		}
	}
	matches := c.glob(pattern)
	if len(matches) == 0 {
		// Nothing there to match; the directory it names all of still counts.
		if whole {
			c.check(unescape(pattern, ""), true)
		}
		return
	}
	for _, match := range matches {
		c.check(match, whole || strings.HasSuffix(a.pattern, "/"))
	}
}

// glob is filepath.Glob that gives up: at most maxMatches names, none once the
// command's time on disk is over.
func (c *checker) glob(pattern string) []string {
	found := []string{""}
	for _, part := range strings.Split(strings.Trim(pattern, "/"), "/") {
		var next []string
		for _, dir := range found {
			if time.Now().After(c.deadline) {
				return nil
			}
			if !strings.ContainsAny(part, `*?[\`) {
				next = append(next, dir+"/"+part)
				continue
			}
			for _, name := range names(dir + "/") {
				if ok, _ := filepath.Match(part, name); ok && len(next) < maxMatches {
					next = append(next, dir+"/"+name)
				}
			}
		}
		found = next
	}
	return slices.DeleteFunc(found, func(path string) bool {
		_, err := os.Lstat(path)
		return err != nil
	})
}

// names are the names in a directory, in order.
func names(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := make([]string, len(entries))
	for index, entry := range entries {
		out[index] = entry.Name()
	}
	return out
}

// absolute is path under cwd, "" when that cannot be said. It keeps "..",
// which means something only once symlinks are followed.
func absolute(path, cwd string) string {
	if strings.HasPrefix(path, "/") {
		return path
	}
	if cwd == "" || path == "" {
		return ""
	}
	return strings.TrimRight(cwd, "/") + "/" + path
}

// resolve is path as the kernel reads it: symlinks followed on the way, ".."
// taken from where they lead. The last element stays a link when follow is
// false, since deleting a link leaves what it points to.
func resolve(path string, follow bool) string {
	var parts []string
	for _, part := range strings.Split(path, "/") {
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	real := "/"
	for index, part := range parts {
		if part == ".." {
			real = filepath.Dir(real)
			continue
		}
		next := filepath.Join(real, part)
		if info, err := os.Lstat(next); err == nil && info.Mode()&os.ModeSymlink != 0 && (follow || index < len(parts)-1) {
			if target, err := filepath.EvalSymlinks(next); err == nil {
				next = target
			}
		}
		real = next
	}
	return real
}

// same reports whether two paths name one place, also on a file system that
// does not tell cases apart.
func same(a, b string) bool {
	if a == b {
		return true
	}
	if !strings.EqualFold(a, b) {
		return false
	}
	ai, errA := os.Stat(a)
	bi, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ai, bi)
}

// within reports whether path is strictly inside dir.
func within(path, dir string) bool {
	if dir == "/" {
		return path != "/"
	}
	return len(path) > len(dir) && path[len(dir)] == '/' && same(path[:len(dir)], dir)
}

// forms is a protected place as written and as it resolves.
func forms(places ...string) []string {
	var out []string
	for _, place := range places {
		if place == "" || !strings.HasPrefix(place, "/") {
			continue
		}
		out = append(out, filepath.Clean(place))
		if real := resolve(place, true); real != filepath.Clean(place) {
			out = append(out, real)
		}
	}
	return out
}

// check refuses path if it is a protected place, holds one, or is everything in
// one. follow is whether the delete goes through a link at its end.
func (c *checker) check(path string, follow bool) {
	if path == "" || c.reason != "" {
		return
	}
	real := resolve(path, follow)
	what := c.protected(real)
	if clean := filepath.Clean(path); what == "" && !strings.Contains(path, "/..") && clean != real {
		// A link at home that the delete goes through, and Mewla's own state
		// when it is a link, which is not to be unlinked either.
		switch {
		case follow && c.homeFolder(clean, os.Stat):
			what, real = "a folder of the home directory", clean
		case !follow && slices.ContainsFunc(forms(c.places.State...), func(place string) bool { return same(clean, place) }):
			what, real = "Mewla's state", clean
		}
	}
	if what == "" {
		return
	}
	c.reason = fmt.Sprintf("Mewla refused this command: it would delete %s (%s). Nobody was asked and nobody will be. Go on another way: delete only the files you made yourself, each by its own path, or leave them.", what, real)
}

// protected names the place that makes path one nobody deletes, "" for any
// other path.
func (c *checker) protected(path string) string {
	homes := forms(c.places.Home)
	// holds: path is the place, or deleting path takes the place with it.
	holds := func(place string) bool { return same(path, place) || within(place, path) }
	if path == "/" {
		return "the whole file system"
	}
	// As written and as they resolve: macOS's /home is a link.
	for _, root := range forms("/home", "/Users") {
		if same(path, root) || same(filepath.Dir(path), root) {
			return "a home folder"
		}
	}
	for _, root := range forms("/root") {
		if same(path, root) {
			return "a home folder"
		}
	}
	for _, home := range homes {
		if holds(home) {
			return "the home folder"
		}
	}
	own := forms(c.places.Own...)
	for _, place := range own {
		if same(path, place) || within(path, place) {
			return ""
		}
	}
	for _, root := range forms(c.places.ScratchRoots...) {
		if same(filepath.Dir(path), root) {
			return "another Session's scratch directory"
		}
	}
	for _, dir := range forms(c.places.State...) {
		if holds(dir) || same(filepath.Dir(path), dir) {
			return "part of Mewla's state"
		}
		for _, sub := range []string{"brain/state", "brain/workspace", "secrets", "keys", "work/calendar"} {
			place := filepath.Join(dir, sub)
			if same(path, place) || (sub != "brain/workspace" && within(path, place)) {
				return "part of Mewla's state"
			}
		}
	}
	if isCheckout(path) {
		return "a whole git checkout that is not this Session's own worktree"
	}
	if filepath.Base(path) == ".git" && isCheckout(filepath.Dir(path)) {
		return "a checkout's .git"
	}
	if c.homeFolder(path, os.Lstat) {
		return "a folder of the home directory"
	}
	if c.holdsCheckouts(path) {
		return "a folder that holds git repositories"
	}
	return ""
}

// homeFolder reports a folder directly in the home folder. With os.Lstat a
// link there is not one: deleting it leaves what it points to.
func (c *checker) homeFolder(path string, stat func(string) (os.FileInfo, error)) bool {
	if !slices.ContainsFunc(forms(c.places.Home), func(home string) bool { return same(filepath.Dir(path), home) }) {
		return false
	}
	info, err := stat(path)
	return err == nil && info.IsDir()
}

// holdsCheckouts reports a git checkout one or two folders down from dir.
func (c *checker) holdsCheckouts(dir string) bool {
	if time.Now().After(c.deadline) {
		return false
	}
	listed := 0
	folders := func(dir string) []string {
		var out []string
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if entry.IsDir() && entry.Name() != ".git" && listed < maxListed {
				listed++
				out = append(out, filepath.Join(dir, entry.Name()))
			}
		}
		return out
	}
	children := folders(dir)
	if slices.ContainsFunc(children, isCheckout) {
		return true
	}
	for _, child := range children {
		if time.Now().After(c.deadline) {
			return false
		}
		if slices.ContainsFunc(folders(child), isCheckout) {
			return true
		}
	}
	return false
}

func isCheckout(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// field is one argument a word expands to. glob is set when the shell would
// match it against files, and pattern is then the word with its data escaped.
type field struct {
	text    string
	pattern string
	glob    bool
}

// shellReads reports whether a statement's command is a shell reading its
// script from the redirect.
func shellReads(stmt *syntax.Stmt) bool {
	call, ok := stmt.Cmd.(*syntax.CallExpr)
	if !ok || len(call.Args) == 0 {
		return false
	}
	switch filepath.Base(call.Args[0].Lit()) {
	case "sh", "bash", "zsh", "dash":
		return true
	}
	return false
}

// literal is a word as one string, with no splitting or matching: an
// assignment's value.
func (c *checker) literal(word *syntax.Word, s *state) (string, bool) {
	var out strings.Builder
	for index, part := range word.Parts {
		text, _, ok := c.part(part, s, index == 0, false)
		if !ok {
			return "", false
		}
		out.WriteString(text)
	}
	return out.String(), true
}

// fields expands a word to the arguments it stands for; ok is false for one
// that cannot be read.
func (c *checker) fields(word *syntax.Word, s *state) ([]field, bool) {
	split := *word
	split.Parts = append([]syntax.WordPart(nil), word.Parts...)
	words := []*syntax.Word{&split}
	if syntax.SplitBraces(&split) {
		for _, part := range split.Parts {
			if brace, ok := part.(*syntax.BraceExp); ok && (brace.Sequence || len(brace.Elems) > 32) {
				return nil, false
			}
		}
		words = expand.Braces(&split)
		if len(words) > maxMatches {
			return nil, false
		}
	}
	var out []field
	for _, w := range words {
		var text, pattern strings.Builder
		glob := false
		for index, part := range w.Parts {
			value, matches, ok := c.part(part, s, index == 0, false)
			if !ok {
				return nil, false
			}
			text.WriteString(value)
			if matches && strings.ContainsAny(value, "*?[") {
				glob = true
				pattern.WriteString(value)
				continue
			}
			for _, r := range value {
				if strings.ContainsRune(`*?[]\`, r) {
					pattern.WriteByte('\\')
				}
				pattern.WriteRune(r)
			}
		}
		out = append(out, field{text: text.String(), pattern: pattern.String(), glob: glob})
	}
	return out, true
}

// part is one piece of a word: its value, and whether the shell reads glob
// syntax in it.
func (c *checker) part(part syntax.WordPart, s *state, first, quoted bool) (string, bool, bool) {
	switch p := part.(type) {
	case *syntax.Lit:
		value := p.Value
		if quoted {
			return unescape(value, `$"\`+"`"), false, true
		}
		if first && strings.HasPrefix(value, "~") {
			expanded, ok := c.tilde(value, s)
			if !ok {
				return "", false, false
			}
			value = expanded
		}
		return unescape(value, ""), true, true
	case *syntax.SglQuoted:
		if p.Dollar && strings.Contains(p.Value, `\`) {
			return "", false, false
		}
		return p.Value, false, true
	case *syntax.DblQuoted:
		var out strings.Builder
		for _, inner := range p.Parts {
			value, _, ok := c.part(inner, s, false, true)
			if !ok {
				return "", false, false
			}
			out.WriteString(value)
		}
		return out.String(), false, true
	case *syntax.ParamExp:
		value, ok := c.param(p, s)
		return value, !quoted, ok
	}
	return "", false, false
}

// unescape drops a backslash before the runes in only, or before any rune.
func unescape(text, only string) string {
	if !strings.Contains(text, `\`) {
		return text
	}
	var out strings.Builder
	runes := []rune(text)
	for i := 0; i < len(runes); i++ {
		if runes[i] == '\\' && i+1 < len(runes) && (only == "" || strings.ContainsRune(only, runes[i+1])) {
			i++
		}
		out.WriteRune(runes[i])
	}
	return out.String()
}

func (c *checker) tilde(value string, s *state) (string, bool) {
	name, rest, slashed := strings.Cut(value[1:], "/")
	home := c.places.Home
	switch name {
	case "":
	case "+":
		home = s.cwd
	case "-":
		return "", false
	case "root":
		home = "/root"
	default:
		home = filepath.Join(filepath.Dir(c.places.Home), name)
	}
	if home == "" {
		return "", false
	}
	if slashed {
		return home + "/" + rest, true
	}
	return home, true
}

func (c *checker) param(p *syntax.ParamExp, s *state) (string, bool) {
	if p.Excl || p.Length || p.Width || p.Index != nil || p.Slice != nil || p.Repl != nil || p.Names != 0 || p.Param == nil {
		return "", false
	}
	name := p.Param.Value
	value, ok := s.vars[name]
	if name == "PWD" {
		value, ok = s.cwd, s.cwd != ""
	}
	if p.Exp != nil {
		switch p.Exp.Op {
		case syntax.ErrorUnset, syntax.ErrorUnsetOrNull:
		case syntax.DefaultUnset, syntax.DefaultUnsetOrNull:
			if ok && value == "" && p.Exp.Word != nil {
				return c.literal(p.Exp.Word, s)
			}
		default:
			return "", false
		}
	}
	return value, ok
}
