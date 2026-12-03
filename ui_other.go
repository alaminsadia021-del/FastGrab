//go:build !windows

package main

func runUI(url string, noBrowser, browserMode bool) {
	if !noBrowser {
		openBrowser(url)
	}
	select {}
}

// No native window outside Windows; the browser tab is the UI.
func showWindow() {}
