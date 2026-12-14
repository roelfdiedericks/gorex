package main

// Android's web view loads no custom schemes: MyGo serves them there at
// https://<scheme>.localhost, and gives the core the scheme's own URLs
// back in its events, so only the addresses written into a page change.
func init() {
	assetOrigin = "https://gorex-asset.localhost"
}
