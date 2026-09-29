// Command sdlc is the sdloop engine: it reads where an epic stands and
// proposes the next step toward done (assignment.md).
package main

import "github.com/alecthomas/kong"

// CLI is the command tree. Commands arrive with the first epic.
type CLI struct{}

func main() {
	var cli CLI
	kong.Parse(&cli, kong.Description("Where does the work stand, and what is the next step toward done?"))
}
