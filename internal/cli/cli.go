// Package cli implements the minigit command-line interface.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
)

// env carries the process I/O streams for a command.
type env struct {
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
}

type command struct {
	run   func(e *env, args []string) error
	usage string
}

var commands = map[string]command{}

func register(name, usage string, run func(e *env, args []string) error) {
	commands[name] = command{run: run, usage: usage}
}

// usageError marks an error caused by bad command-line arguments.
type usageError struct{ msg string }

func (u *usageError) Error() string { return u.msg }

func usagef(format string, a ...any) error {
	return &usageError{msg: fmt.Sprintf(format, a...)}
}

// exitError carries a specific exit status without an error message.
type exitError struct{ code int }

func (x *exitError) Error() string { return fmt.Sprintf("exit status %d", x.code) }

// Main runs minigit with the given arguments and returns the exit status.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	for len(args) >= 2 && args[0] == "-C" {
		if err := os.Chdir(args[1]); err != nil {
			fmt.Fprintf(stderr, "fatal: cannot change to '%s': %v\n", args[1], err)
			return 128
		}
		args = args[2:]
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		printHelp(stdout)
		if len(args) == 0 {
			return 1
		}
		return 0
	}
	if args[0] == "--version" || args[0] == "version" {
		fmt.Fprintln(stdout, "minigit version 0.1.0")
		return 0
	}
	cmd, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "minigit: '%s' is not a minigit command. See 'minigit help'.\n", args[0])
		return 1
	}
	e := &env{stdin: stdin, stdout: stdout, stderr: stderr}
	err := cmd.run(e, args[1:])
	if err == nil {
		return 0
	}
	var xe *exitError
	if errors.As(err, &xe) {
		return xe.code
	}
	var ue *usageError
	if errors.As(err, &ue) {
		fmt.Fprintf(stderr, "error: %s\nusage: %s\n", ue.msg, cmd.usage)
		return 129
	}
	fmt.Fprintf(stderr, "fatal: %v\n", err)
	return 128
}

func printHelp(w io.Writer) {
	fmt.Fprintln(w, "usage: minigit [-C <path>] <command> [<args>]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "commands:")
	names := make([]string, 0, len(commands))
	for n := range commands {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(w, "   %s\n", commands[n].usage)
	}
}

func readAll(e *env) ([]byte, error) { return io.ReadAll(e.stdin) }
