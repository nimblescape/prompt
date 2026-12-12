module github.com/nimblescape/prompt

// The lowest Go that golang.org/x/term v0.49.0 accepts, so that every program on a current
// Go can use this module.
go 1.26.0

// golang.org/x/term (BSD-3-Clause, the Go project) switches the terminal into raw mode and
// tells whether a file is a terminal and how wide it is. golang.org/x/sys comes with it.
require golang.org/x/term v0.49.0

require golang.org/x/sys v0.51.0 // indirect
