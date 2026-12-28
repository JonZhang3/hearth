package core

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"mvdan.cc/sh/v3/syntax"
)

var (
	// shellLanguages are the fence tags of code a POSIX shell runs.
	shellLanguages = []string{"sh", "shell", "bash", "zsh", "shellscript"}
	// sessionLanguages are the fence tags of a copied Terminal session, where
	// only the lines behind a prompt are commands.
	sessionLanguages     = []string{"", "console", "shell-session", "shellsession", "terminal", "text", "txt", "plaintext"}
	powerShellLanguages  = []string{"powershell", "ps1", "pwsh"}
	batchLanguages       = []string{"bat", "batch", "cmd"}
	replyPlaceholder     = regexp.MustCompile(`<[A-Za-z](?:[^<>\n|&;]*[^<>\s|&;])?>`)
	windowsPlainArgument = regexp.MustCompile(`^[A-Za-z0-9_./:=@,+~-]+$`)
)

// shellStateCommands only change the shell they run in. A command from a reply
// gets a shell of its own, so alone they would do nothing.
var shellStateCommands = []string{"cd", "pushd", "popd", "export", "declare", "local", "readonly", "typeset", "unset", "alias", "unalias", "source", ".", "set", "shopt", "setopt"}

// windowsForeignCommands exist in cmd.exe, but do something else there than
// their POSIX namesakes.
var windowsForeignCommands = []string{"mkdir", "rmdir", "find", "sort", "date", "time", "start", "echo", "set", "type", "more", "exit"}

// IsCommandBlock tells a code block of shell commands from other code and from
// a script meant for a file. It needs only the start of the block, so the
// answer does not change while a reply is still being written.
func IsCommandBlock(language, code string) bool {
	language = strings.ToLower(language)
	return (slices.Contains(shellLanguages, language) || slices.Contains(powerShellLanguages, language) || slices.Contains(batchLanguages, language)) &&
		!strings.HasPrefix(strings.TrimSpace(code), "#!")
}

// ReplyCommand reads the command in a code block of an agent's reply. It
// reports false for anything that is not surely a complete command for the
// shell it would run in: other languages, scripts meant for a file, blocks
// with placeholders, and text that hides characters from the reader. windows
// tells that the command would run in cmd.exe.
func ReplyCommand(language, code string, windows bool) (c.ReplyCommand, bool) {
	none := c.ReplyCommand{}
	code = strings.TrimSpace(strings.ReplaceAll(code, "\r\n", "\n"))
	if code == "" || len(code) > c.MaxReplyCommandBytes || strings.HasPrefix(code, "#!") || strings.ContainsFunc(code, hiddenCharacter) {
		return none, false
	}
	language = strings.ToLower(language)
	switch {
	case slices.Contains(powerShellLanguages, language):
		return c.ReplyCommand{Command: code, PowerShell: true}, windows && !replyPlaceholder.MatchString(code)
	case slices.Contains(batchLanguages, language):
		return c.ReplyCommand{Command: code}, windows && !strings.Contains(code, "\n") && !replyPlaceholder.MatchString(code)
	case slices.Contains(shellLanguages, language), slices.Contains(sessionLanguages, language):
		if startsWithPrompt(code) {
			commands, ok := promptCommands(code)
			if !ok {
				return none, false
			}
			code = commands
		} else if slices.Contains(sessionLanguages, language) {
			return none, false
		}
		if code, ok := shellCommand(code, windows); ok {
			return c.ReplyCommand{Command: code}, true
		}
	}
	return none, false
}

// hiddenCharacter reports a character that the reader does not see, or that
// makes the text read differently from what would run.
func hiddenCharacter(r rune) bool {
	return r != '\n' && r != '\t' && unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
}

// startsWithPrompt reports a copied Terminal session. A "$ " further down can
// be part of a command, such as text it writes to a file.
func startsWithPrompt(code string) bool {
	for line := range strings.SplitSeq(code, "\n") {
		if strings.TrimSpace(line) != "" && !strings.HasPrefix(line, "#") {
			return strings.HasPrefix(line, "$ ")
		}
	}
	return false
}

// promptCommands takes the commands of a copied Terminal session from behind
// its "$ " prompts, with the lines they continue on, and leaves their output.
// It reports false when a command does not end before the next one.
func promptCommands(code string) (string, bool) {
	var commands []string
	unfinished := false
	for line := range strings.SplitSeq(code, "\n") {
		command, prompt := strings.CutPrefix(line, "$ ")
		switch {
		case prompt && unfinished:
			return "", false
		case prompt:
			commands = append(commands, command)
		case unfinished:
			commands[len(commands)-1] += "\n" + strings.TrimPrefix(line, "> ")
		default:
			continue
		}
		command = commands[len(commands)-1]
		_, err := syntax.NewParser().Parse(strings.NewReader(command), "")
		unfinished = strings.HasSuffix(command, `\`) || syntax.IsIncomplete(err)
	}
	return strings.Join(commands, "\n"), !unfinished
}

// shellCommand checks that code is a complete shell command that has an effect
// of its own. For cmd.exe it returns the same command in that shell's syntax,
// and only where both read it alike.
func shellCommand(code string, windows bool) (string, bool) {
	file, err := syntax.NewParser().Parse(strings.NewReader(code), "")
	if err != nil || replyPlaceholder.MatchString(code) {
		return "", false
	}
	effective := false
	for _, statement := range file.Stmts {
		switch command := statement.Cmd.(type) {
		case *syntax.CallExpr:
			if len(command.Args) == 0 || slices.Contains(shellStateCommands, command.Args[0].Lit()) {
				continue
			}
		case *syntax.DeclClause, *syntax.FuncDecl, nil:
			continue
		}
		effective = true
	}
	elided := false
	syntax.Walk(file, func(node syntax.Node) bool {
		// "..." stands for something the reader has to fill in.
		if word, ok := node.(*syntax.Word); ok && word.Lit() == "..." {
			elided = true
		}
		return !elided
	})
	if !effective || elided {
		return "", false
	}
	if !windows {
		return code, true
	}
	var commands []string
	for _, statement := range file.Stmts {
		command, ok := windowsCommand(statement)
		if !ok {
			return "", false
		}
		commands = append(commands, command)
	}
	return strings.Join(commands, " & "), true
}

// windowsCommand writes one POSIX statement for cmd.exe. Only plain words,
// possibly joined with &&, mean the same in both.
func windowsCommand(statement *syntax.Stmt) (string, bool) {
	if statement.Negated || statement.Background || statement.Coprocess || len(statement.Redirs) > 0 {
		return "", false
	}
	switch command := statement.Cmd.(type) {
	case *syntax.BinaryCmd:
		left, leftOK := windowsCommand(command.X)
		right, rightOK := windowsCommand(command.Y)
		return left + " && " + right, leftOK && rightOK && command.Op == syntax.AndStmt
	case *syntax.CallExpr:
		if len(command.Args) == 0 || len(command.Assigns) > 0 {
			return "", false
		}
		words := make([]string, len(command.Args))
		for i, word := range command.Args {
			words[i] = word.Lit()
			// cmd.exe does not read a leading ~ as the home directory.
			if !windowsPlainArgument.MatchString(words[i]) || strings.HasPrefix(words[i], "~") {
				return "", false
			}
		}
		if slices.Contains(windowsForeignCommands, words[0]) || strings.Contains(words[0], "/") {
			return "", false
		}
		return strings.Join(words, " "), true
	}
	return "", false
}
