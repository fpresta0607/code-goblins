// Package sourceguard holds the tests that read every Go file of the fleet
// for a read, a removal or a process start that goes around fsx or execx,
// and for free text on a command line. They live apart from fsx and execx,
// which build otherwise on each system, so a Go change that reaches them
// reaches only this package, which every system builds alike.
package sourceguard
