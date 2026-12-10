//go:build !android

package main

// devicePublicKey is "" where GoRex logs in with ssh's own keys, as on
// every system but Android.
func devicePublicKey() string { return "" }
