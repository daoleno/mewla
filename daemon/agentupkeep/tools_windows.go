package agentupkeep

import "os/exec"

func ownGroup(*exec.Cmd) {}

func writable(string) bool { return false }
