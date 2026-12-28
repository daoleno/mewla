// A native stand-in for the two updaters. Its only releases are other
// builds in the test's directory. It cannot update outside the trial home.
package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var version string

func main() {
	if len(os.Args) < 2 {
		os.Exit(2)
	}
	in := bufio.NewReader(os.Stdin)
	switch os.Args[1] {
	case "--version":
		fmt.Println(version)
	case "-p":
		if _, err := in.ReadString('\n'); err != nil {
			os.Exit(3)
		}
		fmt.Printf(`{"type":"control_response","response":{"subtype":"success","request_id":"mewla-models","response":{"models":[{"value":"model-%s","displayName":"Claude"}]}}}`+"\n", version)
	case "acp":
		if line, err := in.ReadString('\n'); err != nil || !strings.Contains(line, "initialize") {
			os.Exit(4)
		}
		fmt.Printf(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentInfo":{"version":"%s"},"agentCapabilities":{"loadSession":true}}}`+"\n", version)
		_, _ = in.ReadByte()
	case "update":
		home := os.Getenv("HOME")
		root := filepath.Dir(filepath.Dir(home))
		if filepath.Base(home) != "install" || filepath.Base(root) != "trials" || os.Getenv("PRIVATE_TEST_SETTING") != "" ||
			filepath.Dir(os.Args[0]) != filepath.Join(home, ".local", "bin") {
			os.Exit(5)
		}
		next := "1.6.4"
		if filepath.Base(os.Args[0]) == "claude" {
			data, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
			if err != nil {
				os.Exit(6)
			}
			switch string(data) {
			case `{"autoUpdatesChannel":"stable"}`:
				next = "2.1.352"
			case `{"autoUpdatesChannel":"latest"}`:
				next = "2.1.358"
			default:
				os.Exit(7)
			}
		}
		data, err := os.ReadFile(filepath.Join(filepath.Dir(root), next))
		tmp := filepath.Join(home, "candidate")
		if err != nil || os.WriteFile(tmp, data, 0755) != nil || os.Rename(tmp, os.Args[0]) != nil {
			os.Exit(8)
		}
	default:
		os.Exit(9)
	}
}
