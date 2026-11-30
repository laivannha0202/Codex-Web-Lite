package app

import "os"

// homeDir is the operator's home directory, which a command that runs without
// OS containment must not be handed: cwl redirects it into the workspace.
func homeDir() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return h
}
