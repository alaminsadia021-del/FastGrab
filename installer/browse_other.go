//go:build !windows

package main

// No native folder picker outside Windows; the wizard's text field is used.
func browseForFolder() string { return "" }
