package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/CarlOpenLab/omniflow/internal/mcp"
)

// runCLI handles the command-line subcommands. It returns true when a
// subcommand was handled and the GUI should not start.
func runCLI(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "mcp":
		return runMCP()
	case "list":
		runList()
		return true
	case "run":
		runSend(args[1:])
		return true
	case "curl":
		runCurl(args[1:])
		return true
	case "captures":
		runCaptures()
		return true
	case "test":
		runTests(args[1:])
		return true
	case "help", "-h", "--help":
		printCLIHelp()
		return true
	}
	return false
}

func printCLIHelp() {
	fmt.Println("OmniFlow CLI")
	fmt.Println()
	fmt.Println("Usage:")
	fmt.Println("  omniflow                  start the desktop app")
	fmt.Println("  omniflow list             list saved collections and requests")
	fmt.Println("  omniflow run <name|id>    send a saved request and print the result")
	fmt.Println("  omniflow curl <name|id>   print a saved request as curl")
	fmt.Println("  omniflow captures         list captures from the running app")
	fmt.Println("  omniflow test [name]      run assertion scripts (all, or one collection)")
	fmt.Println("  omniflow mcp              start the MCP server on stdin/stdout")
}

func backendOrDie() *mcpBackend {
	b, err := newMCPBackend()
	if err != nil {
		fmt.Fprintln(os.Stderr, "omniflow:", err)
		os.Exit(1)
	}
	return b
}

func runList() {
	b := backendOrDie()
	cols, err := b.ListCollections()
	if err != nil {
		fmt.Fprintln(os.Stderr, "omniflow:", err)
		os.Exit(1)
	}
	if len(cols) == 0 {
		fmt.Println("No saved requests")
		return
	}
	for _, c := range cols {
		fmt.Printf("%s (%d requests)\n", c.Name, len(c.Requests))
		for _, r := range c.Requests {
			fmt.Printf("  %s %s — %s\n", r.Method, r.URL, r.Name)
		}
	}
}

func runSend(args []string) {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "omniflow: run needs a request name or id")
		os.Exit(1)
	}
	b := backendOrDie()
	overrides := parseOverrides(args[1:])
	res, err := b.SendRequest(args[0], overrides)
	if err != nil {
		fmt.Fprintln(os.Stderr, "omniflow:", err)
		os.Exit(1)
	}
	out, _ := json.MarshalIndent(res, "", "  ")
	fmt.Println(string(out))
	if res.Err != "" {
		os.Exit(1)
	}
}

// parseOverrides reads key=value arguments sent to `omniflow run`.
func parseOverrides(args []string) map[string]string {
	out := map[string]string{}
	for _, a := range args {
		k, v, ok := strings.Cut(a, "=")
		if !ok {
			continue
		}
		out[k] = v
	}
	return out
}

func runCurl(args []string) {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "omniflow: curl needs a request name or id")
		os.Exit(1)
	}
	b := backendOrDie()
	cmd, err := b.GetCurl(args[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "omniflow:", err)
		os.Exit(1)
	}
	fmt.Println(cmd)
}

func runCaptures() {
	b := backendOrDie()
	flows, err := b.ListFlows()
	if err != nil {
		fmt.Fprintln(os.Stderr, "omniflow:", err)
		os.Exit(1)
	}
	out, _ := json.MarshalIndent(flows, "", "  ")
	fmt.Println(string(out))
}

// runMCP starts the MCP server on stdin/stdout: one JSON-RPC message per
// line, one reply per line.
func runMCP() bool {
	b := backendOrDie()
	s := mcp.New(b)
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		if reply := s.Handle(line); reply != nil {
			_, _ = os.Stdout.Write(reply)
		}
	}
	return true
}

func runTests(args []string) {
	b := backendOrDie()
	ref := ""
	if len(args) > 0 {
		ref = args[0]
	}
	rep, err := b.RunTests(ref)
	if err != nil {
		fmt.Fprintln(os.Stderr, "omniflow:", err)
		os.Exit(1)
	}
	out, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Println(string(out))
	if rep.Failed > 0 {
		os.Exit(1)
	}
}
