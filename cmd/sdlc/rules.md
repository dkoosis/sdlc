Rules that hold in every session:

- When you mention a task, pull request or note to dk, give its title, not only its ID. dk does not remember IDs.
- Before you tell dk the state of something (a pull request merged, a task claimed, what a file says), run the command that shows it and read the output. What you saw earlier in the session may have changed.
- Ask a secrets file only whether a name is set, with a command that cannot print the value: `rg -c NAME file`.
